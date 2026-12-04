package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Timing of the calls to the gateway and to S3
const (
	// Longest a single request may take; the slowest one is an image upload
	requestTimeout = 10 * time.Second
	// Pause between attempts while waiting for the gateway to start
	retryDelay = 3 * time.Second
)

func main() {
	gqlURL := flag.String("url", envOr("GRAPHQL_URL", "http://localhost:8080/graphql"), "GraphQL endpoint")
	s3URL := flag.String("s3-url", os.Getenv("S3_URL"), "where to reach S3 if not where the browser does, e.g. http://s3:9000 inside Docker")
	wait := flag.Duration("wait", envDuration("SEED_WAIT", 0), "keep retrying until the gateway answers, for up to this long")
	withImages := flag.Bool("images", true, "upload a generated image for each product")
	force := flag.Bool("force", false, "seed even if there is data already (duplicates products and orders; accounts are reused)")
	flag.Parse()

	if os.Getenv("SEED") == "false" {
		log.Println("SEED=false: skipping")
		return
	}

	c := &client{url: *gqlURL, http: &http.Client{Timeout: requestTimeout}, s3URL: *s3URL}

	adminToken, products, err := c.waitForState(*wait)
	if err != nil {
		log.Fatalf("gateway not ready: %v", err)
	}

	switch {
	case *force || (adminToken == "" && products == 0):
		seedAll(c, *withImages)
	case !*withImages:
		log.Printf("Data found (%d products): nothing to do", products)
	default:
		if adminToken == "" {
			// The account database was reset but the catalog was not
			log.Printf("Data found (%d products) but no admin account: creating it", products)
			if _, adminToken, err = c.registerOrLogin(admin); err != nil {
				log.Fatalf("creating the admin account: %v", err)
			}
		}
		log.Printf("Data found (%d products): not seeding, checking product images", products)
		removed, replaced, err := c.as(adminToken).repairImages()
		if err != nil {
			log.Fatalf("repairing images: %v", err)
		}
		log.Printf("Images: %d missing files removed, %d products got a new placeholder", removed, replaced)
	}
}

// waitForState returns the token of the sample admin (empty if that account
// does not exist) and the number of products, retrying while the gateway or
// the services behind it are still starting
func (c *client) waitForState(wait time.Duration) (string, int, error) {
	deadline := time.Now().Add(wait)
	for {
		var out struct {
			Products struct{ Total int } `json:"products"`
		}
		err := c.do(`{ products(pagination: {take: 1}) { total } }`, nil, &out)
		if err == nil {
			token, loginErr := c.login(admin)
			switch {
			case loginErr == nil:
				return token, out.Products.Total, nil
			case strings.Contains(loginErr.Error(), errInvalidCredentials):
				return "", out.Products.Total, nil
			}
			err = loginErr
		}
		if time.Now().After(deadline) {
			return "", 0, err
		}
		log.Printf("Waiting for the gateway: %v", err)
		time.Sleep(retryDelay)
	}
}

// repairImages removes images whose file no longer exists, and uploads a
// placeholder for products that are left without images because of it
func (c *client) repairImages() (removed int, replaced int, err error) {
	const pageSize = 100
	index := 0
	for skip := 0; ; skip += pageSize {
		var page struct {
			Products struct {
				HasMore bool `json:"hasMore"`
				Items   []struct {
					ID     string `json:"id"`
					Name   string `json:"name"`
					Images []struct {
						Key string `json:"key"`
						URL string `json:"url"`
					} `json:"images"`
				} `json:"items"`
			} `json:"products"`
		}
		err := c.do(`query($skip: Int!, $take: Int!) { products(pagination: {skip: $skip, take: $take}) { hasMore items { id name images { key url } } } }`,
			map[string]any{"skip": skip, "take": pageSize}, &page)
		if err != nil {
			return removed, replaced, err
		}

		for _, p := range page.Products.Items {
			var missing []string
			for _, img := range p.Images {
				exists, err := c.fileExists(img.URL)
				if err != nil {
					return removed, replaced, err
				}
				if !exists {
					missing = append(missing, img.Key)
				}
			}
			// The placeholder is added before removing the broken images: if this is
			// interrupted, the product keeps an image and the next run removes the rest.
			// Products that never had images are left as they are.
			if len(missing) > 0 && len(missing) == len(p.Images) {
				// A product at the limit (8) has no room for the placeholder
				if len(missing) >= maxImagesPerProduct {
					if err := c.removeImage(p.ID, missing[0]); err != nil {
						return removed, replaced, err
					}
					missing, removed = missing[1:], removed+1
				}
				if err := c.uploadImage(p.ID, index); err != nil {
					return removed, replaced, fmt.Errorf("adding image to %q: %w", p.Name, err)
				}
				replaced++
				fmt.Printf("image    %s  %s\n", p.ID, p.Name)
			}
			for _, key := range missing {
				if err := c.removeImage(p.ID, key); err != nil {
					return removed, replaced, err
				}
				removed++
			}
			index++
		}
		if !page.Products.HasMore {
			return removed, replaced, nil
		}
	}
}

// maxImagesPerProduct matches the limit of the catalog service
const maxImagesPerProduct = 8

func (c *client) removeImage(productID, key string) error {
	err := c.do(`mutation($input: ProductImageInput!) { removeProductImage(input: $input) { id } }`,
		map[string]any{"input": map[string]any{"productId": productID, "key": key}}, &struct{}{})
	if err != nil {
		return fmt.Errorf("removing %s: %w", key, err)
	}
	return nil
}

// fileExists checks an image URL the way a browser would load it
func (c *client) fileExists(imageURL string) (bool, error) {
	res, err := c.http.Head(c.s3(imageURL))
	if err != nil {
		return false, err
	}
	res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	default:
		return false, fmt.Errorf("HEAD %s: HTTP %d", imageURL, res.StatusCode)
	}
}

// s3 points a URL from the API (upload form or image) to s3URL, when set
func (c *client) s3(raw string) string {
	if c.s3URL == "" {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	base, err := url.Parse(c.s3URL)
	if err != nil {
		return raw
	}
	u.Scheme, u.Host = base.Scheme, base.Host
	return u.String()
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(os.Getenv(key)); err == nil {
		return d
	}
	return def
}

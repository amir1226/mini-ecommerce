package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"strings"
)

// maxErrorBody limits how much of an S3 error response is printed (the
// error is a short XML document; this only guards against a huge body)
const maxErrorBody = 4 << 10 // 4 KB

// uploadImage adds a generated image to a product with the same flow a browser
// uses: request a form, upload the file directly to storage, confirm it.
func (c *client) uploadImage(productID string, index int) error {
	var req struct {
		RequestProductImageUpload struct {
			URL    string `json:"url"`
			Key    string `json:"key"`
			Fields []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"fields"`
		} `json:"requestProductImageUpload"`
	}
	err := c.do(
		`mutation($input: ImageUploadInput!) { requestProductImageUpload(input: $input) { url key fields { name value } } }`,
		map[string]any{"input": map[string]any{"productId": productID, "contentType": "image/png"}},
		&req,
	)
	if err != nil {
		return fmt.Errorf("requesting upload: %w", err)
	}
	form := req.RequestProductImageUpload

	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for _, f := range form.Fields {
		w.WriteField(f.Name, f.Value)
	}
	// The file must be the last field
	fw, err := w.CreateFormFile("file", "image.png")
	if err != nil {
		return err
	}
	if err := png.Encode(fw, placeholderImage(index)); err != nil {
		return err
	}
	w.Close()

	res, err := c.http.Post(c.s3(form.URL), w.FormDataContentType(), &body)
	if err != nil {
		return fmt.Errorf("uploading: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, maxErrorBody))
		return fmt.Errorf("uploading: HTTP %d %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}

	var confirmed struct{}
	err = c.do(
		`mutation($input: ProductImageInput!) { confirmProductImageUpload(input: $input) { id } }`,
		map[string]any{"input": map[string]any{"productId": productID, "key": form.Key}},
		&confirmed,
	)
	if err != nil {
		return fmt.Errorf("confirming: %w", err)
	}
	return nil
}

// Placeholder images: a solid color crossed by diagonal stripes of a darker
// shade of it, with a different color for each product so they are easy to
// tell apart in a list.
const (
	// 4:3, a common aspect ratio for product photos
	placeholderWidth  = 480
	placeholderHeight = 360
	// Width of each stripe, in pixels along a row
	stripeWidth = 40
	// Stripes are the base color at 80% of its brightness
	stripeBrightness = 0.8
)

// placeholderColors are used in order, one per product, starting over after the last one
var placeholderColors = []color.RGBA{
	{R: 0x4e, G: 0x79, B: 0xa7, A: 0xff}, // blue
	{R: 0xf2, G: 0x8e, B: 0x2b, A: 0xff}, // orange
	{R: 0xe1, G: 0x57, B: 0x59, A: 0xff}, // red
	{R: 0x76, G: 0xb7, B: 0xb2, A: 0xff}, // teal
	{R: 0x59, G: 0xa1, B: 0x4f, A: 0xff}, // green
	{R: 0xed, G: 0xc9, B: 0x48, A: 0xff}, // yellow
	{R: 0xb0, G: 0x7a, B: 0xa1, A: 0xff}, // purple
	{R: 0xff, G: 0x9d, B: 0xa7, A: 0xff}, // pink
	{R: 0x9c, G: 0x75, B: 0x5f, A: 0xff}, // brown
	{R: 0xba, G: 0xb0, B: 0xac, A: 0xff}, // gray
}

// placeholderImage returns the placeholder of the product at position index
func placeholderImage(index int) image.Image {
	base := placeholderColors[index%len(placeholderColors)]
	stripe := darken(base, stripeBrightness)

	img := image.NewRGBA(image.Rect(0, 0, placeholderWidth, placeholderHeight))
	for y := 0; y < placeholderHeight; y++ {
		for x := 0; x < placeholderWidth; x++ {
			// x+y is constant along each diagonal; every stripeWidth pixels the color alternates
			if (x+y)/stripeWidth%2 == 0 {
				img.Set(x, y, base)
			} else {
				img.Set(x, y, stripe)
			}
		}
	}
	return img
}

// darken scales the brightness of c by factor (0 is black, 1 leaves it unchanged)
func darken(c color.RGBA, factor float64) color.RGBA {
	scale := func(v uint8) uint8 { return uint8(float64(v) * factor) }
	return color.RGBA{R: scale(c.R), G: scale(c.G), B: scale(c.B), A: c.A}
}

// Command seed populates the databases with sample accounts, products (with a
// generated image each) and orders through the GraphQL gateway.
//
// Products are created by an admin account (admin@example.com), and each sample
// account logs in to create its own orders. The passwords are in this file:
// they are for local development only.
//
// It only seeds empty databases, so running it again creates no duplicates.
// When there is data already, it replaces product images whose files are
// missing (the local S3 emulator loses its files when it restarts).
//
// docker compose runs it on every startup (the seed service). By hand, with the
// stack running:
//
//	go run ./scripts/seed
//	go run ./scripts/seed -force    # seed again even if there is data
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
)

type product struct {
	Name        string
	Description string
	Price       float64
}

type sampleAccount struct {
	Name, Email, Password string
}

// admin must be in ADMIN_EMAILS of the account service (docker-compose.yaml)
var admin = sampleAccount{"Admin", "admin@example.com", "admin-password"}

// samplePassword is the password of every sample customer
const samplePassword = "password123"

var accounts = []sampleAccount{
	{"Ana Torres", "ana@example.com", samplePassword},
	{"Carlos Ruiz", "carlos@example.com", samplePassword},
	{"Lucía Gómez", "lucia@example.com", samplePassword},
	{"Diego Martínez", "diego@example.com", samplePassword},
	{"Sofía Herrera", "sofia@example.com", samplePassword},
}

var products = []product{
	{"Laptop Pro 14", "Laptop de 14 pulgadas con procesador de 12 núcleos y 32 GB de RAM", 1899.99},
	{"Laptop Air 13", "Laptop ultraligera de 13 pulgadas ideal para viajes", 1199.00},
	{"Laptop Gamer X17", "Laptop gamer de 17 pulgadas con tarjeta gráfica RTX y pantalla de 240 Hz", 2499.50},
	{"Teclado mecánico RGB", "Teclado mecánico con switches rojos e iluminación RGB", 89.90},
	{"Teclado inalámbrico slim", "Teclado inalámbrico bluetooth delgado y silencioso", 49.99},
	{"Mouse gamer", "Mouse gamer con sensor óptico de 26000 DPI y 8 botones", 59.90},
	{"Mouse inalámbrico", "Mouse inalámbrico ergonómico con batería recargable", 29.99},
	{"Monitor 27 4K", "Monitor de 27 pulgadas con resolución 4K y panel IPS", 449.00},
	{"Monitor curvo 34", "Monitor curvo ultrawide de 34 pulgadas para gaming y productividad", 699.00},
	{"Audífonos noise cancelling", "Audífonos inalámbricos con cancelación de ruido y 30 horas de batería", 299.00},
	{"Audífonos gamer", "Audífonos gamer con micrófono y sonido envolvente 7.1", 79.50},
	{"Webcam Full HD", "Cámara web 1080p con micrófono integrado para videollamadas", 69.00},
	{"Silla ergonómica", "Silla de oficina ergonómica con soporte lumbar ajustable", 349.00},
	{"Escritorio elevable", "Escritorio eléctrico de altura ajustable para trabajar de pie", 529.00},
	{"Disco SSD 1TB", "Unidad de estado sólido NVMe de 1 TB de alta velocidad", 109.99},
	{"Disco externo 2TB", "Disco duro externo portátil USB-C de 2 TB", 89.00},
	{"Hub USB-C", "Adaptador hub USB-C con HDMI, lector de tarjetas y carga", 39.90},
	{"Tablet 11", "Tablet de 11 pulgadas con lápiz incluido", 599.00},
	{"Smartwatch deportivo", "Reloj inteligente con GPS, monitor cardíaco y resistencia al agua", 249.00},
	{"Parlante bluetooth", "Parlante portátil bluetooth resistente al agua", 99.00},
}

// orders maps an account index to a list of orders; each order maps a product index to a quantity
var orders = map[int][]map[int]int{
	0: {{0: 1, 3: 1, 5: 1}, {9: 2}},
	1: {{2: 1, 10: 1, 5: 1, 8: 1}},
	2: {{1: 1, 6: 1}, {12: 1, 13: 1}, {16: 3}},
	3: {{7: 2, 4: 1, 6: 1}},
	4: {{17: 1, 18: 1}, {19: 2, 14: 1}},
}

type gqlResponse struct {
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

type client struct {
	url  string
	http *http.Client
	// s3URL replaces scheme and host of upload forms and image URLs, which point
	// to where the browser reaches S3 (localhost:9000) and not where this runs
	s3URL string
	// token is sent in the Authorization header, when set
	token string
}

// as returns a client that makes its requests as the account of token
func (c *client) as(token string) *client {
	copy := *c
	copy.token = token
	return &copy
}

func (c *client) do(query string, variables map[string]any, out any) error {
	body, err := json.Marshal(map[string]any{"query": query, "variables": variables})
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	var r gqlResponse
	if err := json.NewDecoder(res.Body).Decode(&r); err != nil {
		return fmt.Errorf("decoding response (HTTP %d): %w", res.StatusCode, err)
	}
	if len(r.Errors) > 0 {
		return fmt.Errorf("graphql error: %s", r.Errors[0].Message)
	}
	return json.Unmarshal(r.Data, out)
}

// searchRefreshWait gives Elasticsearch time to make new products searchable
// (it refreshes every second) before orders look them up by id
const searchRefreshWait = 2 * time.Second

// errInvalidCredentials is the message of the gateway for a failed login
const errInvalidCredentials = "invalid email or password"

// login returns the token of the account
func (c *client) login(a sampleAccount) (string, error) {
	var out struct {
		Login struct{ Token string } `json:"login"`
	}
	err := c.do(`mutation($input: LoginInput!) { login(input: $input) { token } }`,
		map[string]any{"input": map[string]any{"email": a.Email, "password": a.Password}}, &out)
	return out.Login.Token, err
}

// registerOrLogin creates the account, or logs in if it exists already, and
// returns its id and token
func (c *client) registerOrLogin(a sampleAccount) (string, string, error) {
	var out struct {
		Register struct {
			Token   string
			Account struct{ ID string }
		} `json:"register"`
	}
	err := c.do(`mutation($input: RegisterInput!) { register(input: $input) { token account { id } } }`,
		map[string]any{"input": map[string]any{"name": a.Name, "email": a.Email, "password": a.Password}}, &out)
	if err == nil {
		return out.Register.Account.ID, out.Register.Token, nil
	}
	if !strings.Contains(err.Error(), "email already registered") {
		return "", "", err
	}
	token, err := c.login(a)
	if err != nil {
		return "", "", err
	}
	var me struct {
		Me struct{ ID string } `json:"me"`
	}
	if err := c.as(token).do(`{ me { id } }`, nil, &me); err != nil {
		return "", "", err
	}
	return me.Me.ID, token, nil
}

// seedAll creates every sample account, product and order
func seedAll(c *client, withImages bool) {
	_, adminToken, err := c.registerOrLogin(admin)
	if err != nil {
		log.Fatalf("creating the admin account: %v", err)
	}
	fmt.Printf("admin    %s / %s\n", admin.Email, admin.Password)
	asAdmin := c.as(adminToken)

	tokens := make([]string, len(accounts))
	for i, a := range accounts {
		id, token, err := c.registerOrLogin(a)
		if err != nil {
			log.Fatalf("creating account %q: %v", a.Name, err)
		}
		tokens[i] = token
		fmt.Printf("account  %s  %-15s %s / %s\n", id, a.Name, a.Email, a.Password)
	}

	productIDs := make([]string, len(products))
	for i, p := range products {
		var out struct {
			CreateProduct struct{ ID string } `json:"createProduct"`
		}
		err := asAdmin.do(
			`mutation($input: ProductInput!) { createProduct(input: $input) { id } }`,
			map[string]any{"input": map[string]any{
				"name":        p.Name,
				"description": p.Description,
				"price":       p.Price,
			}},
			&out,
		)
		if err != nil {
			log.Fatalf("creating product %q: %v", p.Name, err)
		}
		productIDs[i] = out.CreateProduct.ID
		if withImages {
			if err := asAdmin.uploadImage(productIDs[i], i); err != nil {
				log.Fatalf("adding image to product %q: %v", p.Name, err)
			}
		}
		fmt.Printf("product  %s  %s\n", productIDs[i], p.Name)
	}

	time.Sleep(searchRefreshWait)

	for accIdx, a := range accounts {
		for _, items := range orders[accIdx] {
			orderProducts := []map[string]any{}
			for prodIdx, qty := range items {
				orderProducts = append(orderProducts, map[string]any{"id": productIDs[prodIdx], "quantity": qty})
			}
			var out struct {
				CreateOrder struct {
					ID         string  `json:"id"`
					TotalPrice float64 `json:"totalPrice"`
				} `json:"createOrder"`
			}
			// Orders are created for the account of the token
			err := c.as(tokens[accIdx]).do(
				`mutation($input: OrderInput!) { createOrder(input: $input) { id totalPrice } }`,
				map[string]any{"input": map[string]any{"products": orderProducts}},
				&out,
			)
			if err != nil {
				log.Fatalf("creating order for %q: %v", a.Name, err)
			}
			fmt.Printf("order    %s  %-15s total %.2f\n", out.CreateOrder.ID, a.Name, out.CreateOrder.TotalPrice)
		}
	}

	fmt.Printf("\nSeeded %d accounts (and the admin), %d products and orders.\n", len(accounts), len(products))
}

// Command seed populates the databases with sample accounts, products (with a
// generated image each) and orders through the GraphQL gateway.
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
	"time"
)

type product struct {
	Name        string
	Description string
	Price       float64
}

var accounts = []string{
	"Ana Torres",
	"Carlos Ruiz",
	"Lucía Gómez",
	"Diego Martínez",
	"Sofía Herrera",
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
}

func (c *client) do(query string, variables map[string]any, out any) error {
	body, err := json.Marshal(map[string]any{"query": query, "variables": variables})
	if err != nil {
		return err
	}
	res, err := c.http.Post(c.url, "application/json", bytes.NewReader(body))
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

// seedAll creates every sample account, product and order
func seedAll(c *client, withImages bool) {
	accountIDs := make([]string, len(accounts))
	for i, name := range accounts {
		var out struct {
			CreateAccount struct{ ID string } `json:"createAccount"`
		}
		err := c.do(
			`mutation($input: AccountInput!) { createAccount(input: $input) { id } }`,
			map[string]any{"input": map[string]any{"name": name}},
			&out,
		)
		if err != nil {
			log.Fatalf("creating account %q: %v", name, err)
		}
		accountIDs[i] = out.CreateAccount.ID
		fmt.Printf("account  %s  %s\n", accountIDs[i], name)
	}

	productIDs := make([]string, len(products))
	for i, p := range products {
		var out struct {
			CreateProduct struct{ ID string } `json:"createProduct"`
		}
		err := c.do(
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
			if err := c.uploadImage(productIDs[i], i); err != nil {
				log.Fatalf("adding image to product %q: %v", p.Name, err)
			}
		}
		fmt.Printf("product  %s  %s\n", productIDs[i], p.Name)
	}

	time.Sleep(searchRefreshWait)

	for accIdx := range accounts {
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
			err := c.do(
				`mutation($input: OrderInput!) { createOrder(input: $input) { id totalPrice } }`,
				map[string]any{"input": map[string]any{
					"accountId": accountIDs[accIdx],
					"products":  orderProducts,
				}},
				&out,
			)
			if err != nil {
				log.Fatalf("creating order for %q: %v", accounts[accIdx], err)
			}
			fmt.Printf("order    %s  %-15s total %.2f\n", out.CreateOrder.ID, accounts[accIdx], out.CreateOrder.TotalPrice)
		}
	}

	fmt.Printf("\nSeeded %d accounts, %d products and orders.\n", len(accounts), len(products))
}

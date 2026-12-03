//go:build integration

package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/amir1226/mini-ecommerce/internal/testutil"
	"github.com/google/uuid"
)

// Integration tests against a real Elasticsearch. Run with the stack up:
//
//	go test -tags integration ./catalog/
//
// Each test uses its own index, deleted at the end. Override the server with
// TEST_ELASTICSEARCH_URL.
const defaultTestElasticsearchURL = "http://127.0.0.1:9200"

func esURL() string {
	return testutil.Env("TEST_ELASTICSEARCH_URL", defaultTestElasticsearchURL)
}

func newTestRepository(t *testing.T) *elasticSearchRepository {
	t.Helper()
	index := testutil.TempElasticsearchIndex(t, esURL())
	repo, err := newElasticSearchRepository(context.Background(), esURL(), index)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

// refresh makes indexed documents visible to search (Elasticsearch is near real-time)
func refresh(t *testing.T, r *elasticSearchRepository) {
	t.Helper()
	res, err := r.client.Indices.Refresh(r.client.Indices.Refresh.WithIndex(r.index))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
}

func put(t *testing.T, r *elasticSearchRepository, products ...Product) {
	t.Helper()
	for _, p := range products {
		if err := r.PutProduct(context.Background(), p); err != nil {
			t.Fatal(err)
		}
	}
	refresh(t, r)
}

func product(name, description string, price float64) Product {
	return Product{ID: uuid.NewString(), Name: name, Description: description, Price: price, Images: []Image{}}
}

func names(products []Product) []string {
	out := make([]string, len(products))
	for i, p := range products {
		out[i] = p.Name
	}
	return out
}

func TestIndexIsCreatedWithAnalyzer(t *testing.T) {
	r := newTestRepository(t)

	res, err := r.client.Indices.GetMapping(r.client.Indices.GetMapping.WithIndex(r.index))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var mapping map[string]struct {
		Mappings struct {
			Properties map[string]struct {
				Type     string `json:"type"`
				Analyzer string `json:"analyzer"`
			} `json:"properties"`
		} `json:"mappings"`
	}
	if err := json.NewDecoder(res.Body).Decode(&mapping); err != nil {
		t.Fatal(err)
	}

	props := mapping[r.index].Mappings.Properties
	for _, field := range []string{"name", "description"} {
		if props[field].Analyzer != "product_text" {
			t.Errorf("%s analyzer = %q, want product_text", field, props[field].Analyzer)
		}
	}
	if props["price"].Type != "double" {
		t.Errorf("price type = %q, want double", props["price"].Type)
	}
}

func TestEnsureIndexIsIdempotent(t *testing.T) {
	r := newTestRepository(t)
	put(t, r, product("Mouse", "", 10))

	// A second service instance starting against the same index must not fail or wipe it
	again, err := newElasticSearchRepository(context.Background(), esURL(), r.index)
	if err != nil {
		t.Fatalf("second start: %v", err)
	}
	_, total, err := again.ListProducts(context.Background(), 0, 10)
	if err != nil || total != 1 {
		t.Fatalf("got total %d (%v), want existing product kept", total, err)
	}
}

func TestPutAndGetProduct(t *testing.T) {
	r := newTestRepository(t)
	ctx := context.Background()

	t.Run("round trip keeps exact values", func(t *testing.T) {
		p := product("Teclado mecánico", "Switches rojos, ñandú & \"comillas\"", 0.1)
		put(t, r, p)
		got, err := r.GetProductByID(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(*got, p) {
			t.Errorf("got %+v, want %+v", *got, p)
		}
	})

	t.Run("missing id", func(t *testing.T) {
		if _, err := r.GetProductByID(ctx, uuid.NewString()); !errors.Is(err, ErrNotFound) {
			t.Fatalf("error = %v, want ErrNotFound", err)
		}
	})

	t.Run("put with an existing id replaces the product", func(t *testing.T) {
		p := product("Viejo", "", 1)
		put(t, r, p)
		p.Name, p.Price = "Nuevo", 2
		put(t, r, p)
		got, err := r.GetProductByID(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Name != "Nuevo" || got.Price != 2 {
			t.Errorf("got %+v, want updated product", *got)
		}
	})
}

func TestListProductsWithIDs(t *testing.T) {
	r := newTestRepository(t)
	ctx := context.Background()
	a, b := product("A", "", 1), product("B", "", 2)
	put(t, r, a, b)

	tests := []struct {
		name string
		ids  []string
		want []string
	}{
		{"no ids", nil, []string{}},
		{"empty slice", []string{}, []string{}},
		{"keeps request order", []string{b.ID, a.ID}, []string{"B", "A"}},
		{"skips missing ids", []string{uuid.NewString(), a.ID, "not-a-uuid"}, []string{"A"}},
		{"only missing ids", []string{uuid.NewString()}, []string{}},
		{"repeated ids return the product once", []string{a.ID, a.ID, b.ID, a.ID}, []string{"A", "B"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			products, err := r.ListProductsWithIDs(ctx, tt.ids)
			if err != nil {
				t.Fatal(err)
			}
			got := names(products)
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("got %v, want %v", got, tt.want)
				}
			}
		})
	}
}

func TestSearchProducts(t *testing.T) {
	r := newTestRepository(t)
	put(t, r,
		product("Mouse inalámbrico", "Ergonómico con batería recargable", 29.99),
		product("Teclado mecánico RGB", "Switches rojos", 89.90),
		product("Audífonos gamer", "Sonido envolvente", 79.50),
		product("Monitor 27 4K", "Panel IPS", 449),
		product("Monitor curvo 34", "Ultrawide", 699),
		product("Webcam", "Incluye monitor de actividad", 50),
		product("Hub USB-C", "Lector de tarjetas", 39.90),
		product("Tablet 11", "Con lápiz", 599),
		product("Laptop Pro", "14 pulgadas", 1899.99),
		product("Té verde", "Infusión", 5),
	)

	tests := []struct {
		name  string
		query string
		want  []string // expected names, in any order; nil only checks that the query does not fail
	}{
		{name: "exact word", query: "mouse", want: []string{"Mouse inalámbrico"}},
		{name: "query without accent finds accented text", query: "inalambrico", want: []string{"Mouse inalámbrico"}},
		{name: "query with accent", query: "inalámbrico", want: []string{"Mouse inalámbrico"}},
		{name: "uppercase with accent", query: "AUDÍFONOS", want: []string{"Audífonos gamer"}},
		// Words of up to 3 letters get no fuzziness, so only accent folding can make these match.
		// ("inalambrico" alone would also match through fuzziness: it is 1 edit away.)
		{name: "accent folding on a short word", query: "te", want: []string{"Té verde"}},
		{name: "accent folding on a short uppercase word", query: "TÉ", want: []string{"Té verde"}},
		{name: "plural finds singular", query: "monitores", want: []string{"Monitor 27 4K", "Monitor curvo 34", "Webcam"}},
		{name: "one typo in a short word", query: "laptp", want: []string{"Laptop Pro"}},
		{name: "one typo in a 6 letter word", query: "teclao", want: []string{"Teclado mecánico RGB"}},
		// With plain AUTO fuzziness "tablet" matched "tarjetas" (2 edits); AUTO:4,7 allows 1 edit at 6 letters
		{name: "fuzziness does not add noise", query: "tablet", want: []string{"Tablet 11"}},
		{name: "matches in the description", query: "pulgadas", want: []string{"Laptop Pro"}},
		{name: "name ranks above description", query: "monitor", want: []string{"Monitor 27 4K", "Monitor curvo 34", "Webcam"}},
		{name: "several words match any of them", query: "mouse teclado", want: []string{"Mouse inalámbrico", "Teclado mecánico RGB"}},
		{name: "no match", query: "refrigerador", want: []string{}},
		{name: "special characters do not break the query", query: `C++ "audio" (usb) OR *`, want: nil},
		{name: "hyphenated word", query: "usb-c", want: []string{"Hub USB-C"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			products, total, err := r.SearchProducts(context.Background(), tt.query, 0, 100)
			if err != nil {
				t.Fatalf("search %q: %v", tt.query, err)
			}
			if tt.want == nil {
				return // only checking that the query does not fail
			}
			got := names(products)
			if int(total) != len(got) {
				t.Errorf("total = %d, but %d products returned", total, len(got))
			}
			if !sameElements(got, tt.want) {
				t.Fatalf("search %q = %v, want %v", tt.query, got, tt.want)
			}
		})
	}

	t.Run("name match ranks above description match", func(t *testing.T) {
		products, _, err := r.SearchProducts(context.Background(), "monitor", 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		if last := products[len(products)-1].Name; last != "Webcam" {
			t.Errorf("ranking = %v, want Webcam (description match) last", names(products))
		}
	})
}

func TestPaginationAndTotals(t *testing.T) {
	r := newTestRepository(t)
	ctx := context.Background()
	for i := range 7 {
		put(t, r, product("Cable", "", float64(i+1)))
	}

	tests := []struct {
		name      string
		skip      uint64
		take      uint64
		wantCount int
	}{
		{"first page", 0, 3, 3},
		{"last partial page", 6, 3, 1},
		{"skip equal to total", 7, 3, 0},
		{"skip beyond total", 50, 3, 0},
	}
	for _, tt := range tests {
		for _, op := range []string{"list", "search"} {
			t.Run(op+"/"+tt.name, func(t *testing.T) {
				var products []Product
				var total uint64
				var err error
				if op == "list" {
					products, total, err = r.ListProducts(ctx, tt.skip, tt.take)
				} else {
					products, total, err = r.SearchProducts(ctx, "cable", tt.skip, tt.take)
				}
				if err != nil {
					t.Fatal(err)
				}
				if len(products) != tt.wantCount {
					t.Errorf("got %d products, want %d", len(products), tt.wantCount)
				}
				// The total is the number of matches, independent of the page
				if total != 7 {
					t.Errorf("total = %d, want 7", total)
				}
			})
		}
	}

	t.Run("pages do not overlap", func(t *testing.T) {
		seen := map[string]bool{}
		for skip := uint64(0); skip < 7; skip += 3 {
			page, _, err := r.ListProducts(ctx, skip, 3)
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range page {
				if seen[p.ID] {
					t.Fatalf("product %s appears in two pages", p.ID)
				}
				seen[p.ID] = true
			}
		}
		if len(seen) != 7 {
			t.Errorf("pages covered %d products, want 7", len(seen))
		}
	})
}

func TestMissingIndexBehavesAsEmptyCatalog(t *testing.T) {
	r := newTestRepository(t)
	ctx := context.Background()

	// Simulate the index being deleted while the service runs
	res, err := r.client.Indices.Delete([]string{r.index})
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()

	if products, total, err := r.ListProducts(ctx, 0, 10); err != nil || total != 0 || len(products) != 0 {
		t.Errorf("list = (%v, %d, %v), want empty", products, total, err)
	}
	if products, total, err := r.SearchProducts(ctx, "mouse", 0, 10); err != nil || total != 0 || len(products) != 0 {
		t.Errorf("search = (%v, %d, %v), want empty", products, total, err)
	}
	if products, err := r.ListProductsWithIDs(ctx, []string{uuid.NewString()}); err != nil || len(products) != 0 {
		t.Errorf("mget = (%v, %v), want empty", products, err)
	}
	if _, err := r.GetProductByID(ctx, uuid.NewString()); !errors.Is(err, ErrNotFound) {
		t.Errorf("get error = %v, want ErrNotFound", err)
	}
}

func TestNewRepositoryUnreachable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := newElasticSearchRepository(ctx, "http://127.0.0.1:1", "x"); err == nil {
		t.Fatal("want error for unreachable Elasticsearch")
	}
}

func sameElements(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	count := map[string]int{}
	for _, v := range a {
		count[v]++
	}
	for _, v := range b {
		count[v]--
		if count[v] < 0 {
			return false
		}
	}
	return true
}

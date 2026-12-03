package catalog

import (
	"context"
	"errors"
	"math"
	"reflect"
	"testing"

	"github.com/google/uuid"
)

// fakeRepository is an in-memory Repository that records the last call
type fakeRepository struct {
	products map[string]Product
	err      error
	addErr   error

	lastCall  string
	lastQuery string
	lastSkip  uint64
	lastTake  uint64
	lastIDs   []string
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{products: map[string]Product{}}
}

func (r *fakeRepository) Close() error { return nil }

func (r *fakeRepository) PutProduct(ctx context.Context, p Product) error {
	if r.err != nil {
		return r.err
	}
	r.products[p.ID] = p
	return nil
}

func (r *fakeRepository) GetProductByID(ctx context.Context, id string) (*Product, error) {
	r.lastCall = "get"
	if r.err != nil {
		return nil, r.err
	}
	p, ok := r.products[id]
	if !ok {
		return nil, ErrNotFound
	}
	// Like Elasticsearch, return a copy: the service must not change stored data
	p.Images = append([]Image(nil), p.Images...)
	return &p, nil
}

func (r *fakeRepository) ListProducts(ctx context.Context, skip, take uint64) ([]Product, uint64, error) {
	r.lastCall, r.lastSkip, r.lastTake = "list", skip, take
	if r.err != nil {
		return nil, 0, r.err
	}
	return r.all(), uint64(len(r.products)), nil
}

func (r *fakeRepository) ListProductsWithIDs(ctx context.Context, ids []string) ([]Product, error) {
	r.lastCall, r.lastIDs = "ids", ids
	if r.err != nil {
		return nil, r.err
	}
	var out []Product
	for _, id := range ids {
		if p, ok := r.products[id]; ok {
			p.Images = append([]Image(nil), p.Images...)
			out = append(out, p)
		}
	}
	return out, nil
}

func (r *fakeRepository) SearchProducts(ctx context.Context, query string, skip, take uint64) ([]Product, uint64, error) {
	r.lastCall, r.lastQuery, r.lastSkip, r.lastTake = "search", query, skip, take
	if r.err != nil {
		return nil, 0, r.err
	}
	return r.all(), uint64(len(r.products)), nil
}

func (r *fakeRepository) all() []Product {
	out := []Product{}
	for _, p := range r.products {
		p.Images = append([]Image(nil), p.Images...)
		out = append(out, p)
	}
	return out
}

func TestPostProductValidation(t *testing.T) {
	tests := []struct {
		name    string
		pName   string
		price   float64
		wantErr error
	}{
		{"valid", "Laptop", 999.99, nil},
		{"one cent is the minimum", "Clip", 0.01, nil},
		{"maximum price", "Avión", 1e9, nil},
		// Below one cent the price would round to 0 cents in order totals
		{"less than one cent", "Clip", 0.009, ErrInvalidPrice},
		{"smallest positive float", "Clip", math.SmallestNonzeroFloat64, ErrInvalidPrice},
		{"one cent above the maximum", "Avión", 1e9 + 0.01, ErrInvalidPrice},
		{"largest float", "Avión", math.MaxFloat64, ErrInvalidPrice},
		{"empty name", "", 10, ErrInvalidName},
		{"blank name", "   ", 10, ErrInvalidName},
		{"zero price", "Gratis", 0, ErrInvalidPrice},
		{"negative zero price", "Gratis", math.Copysign(0, -1), ErrInvalidPrice},
		{"negative price", "Raro", -1, ErrInvalidPrice},
		// NaN compares false with everything: a plain "price <= 0" check accepted it
		{"NaN price", "Raro", math.NaN(), ErrInvalidPrice},
		{"+Inf price", "Raro", math.Inf(1), ErrInvalidPrice},
		{"-Inf price", "Raro", math.Inf(-1), ErrInvalidPrice},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepository()

			p, err := NewService(repo, newFakeStorage()).PostProduct(context.Background(), tt.pName, "desc", tt.price)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				if len(repo.products) != 0 {
					t.Fatal("invalid product must not be stored")
				}
				return
			}
			if _, err := uuid.Parse(p.ID); err != nil {
				t.Errorf("id %q is not a UUID", p.ID)
			}
			if !reflect.DeepEqual(repo.products[p.ID], *p) {
				t.Errorf("stored %+v, want %+v", repo.products[p.ID], *p)
			}
		})
	}
}

func TestPostProductTrimsNameButKeepsDescription(t *testing.T) {
	repo := newFakeRepository()

	p, err := NewService(repo, newFakeStorage()).PostProduct(context.Background(), "  Mouse  ", "  con espacios  ", 10)

	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Mouse" || p.Description != "  con espacios  " {
		t.Errorf("got name=%q description=%q", p.Name, p.Description)
	}
}

func TestPostProductEmptyDescriptionIsAllowed(t *testing.T) {
	if _, err := NewService(newFakeRepository(), newFakeStorage()).PostProduct(context.Background(), "Mouse", "", 10); err != nil {
		t.Fatalf("description is optional: %v", err)
	}
}

func TestPagination(t *testing.T) {
	tests := []struct {
		name     string
		skip     uint64
		take     uint64
		wantTake uint64
		wantErr  error
	}{
		{"default take", 0, 0, 100, nil},
		{"default take with skip", 30, 0, 100, nil},
		{"take capped", 0, 1000, 100, nil},
		{"take kept", 5, 7, 7, nil},
		{"last allowed window", 9900, 100, 100, nil},
		{"window exceeded by one", 9901, 100, 0, ErrPaginationTooDeep},
		{"skip alone exceeds the window", 10001, 1, 0, ErrPaginationTooDeep},
		// skip + take would overflow uint64 and wrap around to a small number
		{"skip near uint64 max", math.MaxUint64, 100, 0, ErrPaginationTooDeep},
	}

	for _, tt := range tests {
		for _, op := range []string{"list", "search"} {
			t.Run(op+"/"+tt.name, func(t *testing.T) {
				repo := newFakeRepository()
				s := NewService(repo, newFakeStorage())

				var err error
				if op == "list" {
					_, _, err = s.GetProducts(context.Background(), tt.skip, tt.take)
				} else {
					_, _, err = s.SearchProducts(context.Background(), "q", tt.skip, tt.take)
				}

				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("error = %v, want %v", err, tt.wantErr)
				}
				if tt.wantErr != nil {
					if repo.lastCall != "" {
						t.Fatal("repository must not be called when pagination is invalid")
					}
					return
				}
				if repo.lastSkip != tt.skip || repo.lastTake != tt.wantTake {
					t.Errorf("repository got skip=%d take=%d, want skip=%d take=%d",
						repo.lastSkip, repo.lastTake, tt.skip, tt.wantTake)
				}
			})
		}
	}
}

func TestGetProductNotFound(t *testing.T) {
	_, err := NewService(newFakeRepository(), newFakeStorage()).GetProduct(context.Background(), "missing")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
}

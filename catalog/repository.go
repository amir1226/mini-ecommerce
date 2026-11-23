package catalog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/elastic/go-elasticsearch/v8"
)

const indexName = "catalog"

var (
	ErrNotFound = errors.New("entity not found")
)

type Repository interface {
	Close() error
	PutProduct(ctx context.Context, product Product) error
	GetProductByID(ctx context.Context, id string) (*Product, error)
	ListProducts(ctx context.Context, skip uint64, take uint64) ([]Product, uint64, error)
	ListProductsWithIDs(ctx context.Context, ids []string) ([]Product, error)
	SearchProducts(ctx context.Context, query string, skip uint64, take uint64) ([]Product, uint64, error)
}

type elasticSearchRepository struct {
	client *elasticsearch.Client
}

type productDocument struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Price       float64 `json:"price"`
}

// searchResult is the subset of the Elasticsearch _search response we use
type searchResult struct {
	Hits struct {
		Total struct {
			Value uint64 `json:"value"`
		} `json:"total"`
		Hits []struct {
			ID     string          `json:"_id"`
			Source productDocument `json:"_source"`
		} `json:"hits"`
	} `json:"hits"`
}

func NewElasticSearchRepository(ctx context.Context, url string) (Repository, error) {
	client, err := elasticsearch.NewClient(elasticsearch.Config{
		Addresses: []string{url},
	})
	if err != nil {
		return nil, err
	}

	// Verify Elasticsearch connectivity
	res, err := client.Ping(
		client.Ping.WithContext(ctx),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to Elasticsearch: %w", err)
	}
	defer res.Body.Close()

	if res.IsError() {
		return nil, fmt.Errorf("elasticsearch returned an error: %s", res.String())
	}

	return &elasticSearchRepository{
		client: client,
	}, nil
}

func (r *elasticSearchRepository) Close() error {
	return nil
}

func (r *elasticSearchRepository) PutProduct(ctx context.Context, product Product) error {
	document := productDocument{
		Name:        product.Name,
		Description: product.Description,
		Price:       product.Price,
	}

	body, err := json.Marshal(document)
	if err != nil {
		return err
	}

	res, err := r.client.Index(
		indexName,
		bytes.NewReader(body),
		r.client.Index.WithDocumentID(product.ID),
		r.client.Index.WithContext(ctx),
	)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.IsError() {
		return fmt.Errorf("elasticsearch indexing error: %s", res.String())
	}

	return nil
}

func (r *elasticSearchRepository) GetProductByID(ctx context.Context, id string) (*Product, error) {
	res, err := r.client.Get(
		indexName,
		id,
		r.client.Get.WithContext(ctx),
	)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	if res.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if res.IsError() {
		return nil, fmt.Errorf("elasticsearch get error: %s", res.String())
	}

	// The Get API wraps the document: {"_id": ..., "found": ..., "_source": {...}}
	var result struct {
		Found  bool            `json:"found"`
		Source productDocument `json:"_source"`
	}
	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		return nil, err
	}
	if !result.Found {
		return nil, ErrNotFound
	}

	return &Product{
		ID:          id,
		Name:        result.Source.Name,
		Description: result.Source.Description,
		Price:       result.Source.Price,
	}, nil
}

func (r *elasticSearchRepository) ListProducts(
	ctx context.Context,
	skip uint64,
	take uint64,
) ([]Product, uint64, error) {
	return r.search(ctx, nil, skip, take)
}

func (r *elasticSearchRepository) ListProductsWithIDs(
	ctx context.Context,
	ids []string,
) ([]Product, error) {
	if len(ids) == 0 {
		return []Product{}, nil
	}

	body, err := json.Marshal(map[string][]string{
		"ids": ids,
	})
	if err != nil {
		return nil, err
	}

	res, err := r.client.Mget(
		bytes.NewReader(body),
		r.client.Mget.WithIndex(indexName),
		r.client.Mget.WithContext(ctx),
	)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	if res.StatusCode == http.StatusNotFound {
		return []Product{}, nil
	}
	if res.IsError() {
		return nil, fmt.Errorf("elasticsearch mget error: %s", res.String())
	}

	var result struct {
		Docs []struct {
			ID     string          `json:"_id"`
			Found  bool            `json:"found"`
			Source json.RawMessage `json:"_source"`
		} `json:"docs"`
	}

	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		return nil, err
	}

	products := make([]Product, 0, len(result.Docs))

	for _, doc := range result.Docs {
		if !doc.Found {
			continue
		}

		var p productDocument
		if err := json.Unmarshal(doc.Source, &p); err != nil {
			return nil, err
		}

		products = append(products, Product{
			ID:          doc.ID,
			Name:        p.Name,
			Description: p.Description,
			Price:       p.Price,
		})
	}

	return products, nil
}

func (r *elasticSearchRepository) SearchProducts(
	ctx context.Context,
	query string,
	skip uint64,
	take uint64,
) ([]Product, uint64, error) {
	return r.search(ctx, map[string]interface{}{
		"multi_match": map[string]interface{}{
			"query":  query,
			"fields": []string{"name", "description"},
		},
	}, skip, take)
}

// search runs a paginated _search; a nil query matches all documents.
// It returns the page of products and the total number of matching documents.
func (r *elasticSearchRepository) search(
	ctx context.Context,
	query map[string]interface{},
	skip uint64,
	take uint64,
) ([]Product, uint64, error) {
	if query == nil {
		query = map[string]interface{}{"match_all": map[string]interface{}{}}
	}

	body, err := json.Marshal(map[string]interface{}{
		"query":            query,
		"track_total_hits": true,
	})
	if err != nil {
		return nil, 0, err
	}

	res, err := r.client.Search(
		r.client.Search.WithBody(bytes.NewReader(body)),
		r.client.Search.WithContext(ctx),
		r.client.Search.WithIndex(indexName),
		r.client.Search.WithFrom(int(skip)),
		r.client.Search.WithSize(int(take)),
	)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()

	// The index is created lazily on the first PutProduct, so a missing index means no products yet
	if res.StatusCode == http.StatusNotFound {
		return []Product{}, 0, nil
	}
	if res.IsError() {
		return nil, 0, fmt.Errorf("elasticsearch search error: %s", res.String())
	}

	var result searchResult
	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		return nil, 0, err
	}

	products := make([]Product, 0, len(result.Hits.Hits))
	for _, hit := range result.Hits.Hits {
		products = append(products, Product{
			ID:          hit.ID,
			Name:        hit.Source.Name,
			Description: hit.Source.Description,
			Price:       hit.Source.Price,
		})
	}

	return products, result.Hits.Total.Value, nil
}

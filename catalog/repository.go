package catalog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/elastic/go-elasticsearch/v8"
)

// defaultIndexName is the Elasticsearch index used by the service
const defaultIndexName = "catalog"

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
	// AddProductImage appends key to the images of the product unless it already
	// has max images (ErrTooManyImages). Adding a key twice has no effect.
	AddProductImage(ctx context.Context, id string, key string, max int) (*Product, error)
	// RemoveProductImage removes key from the images of the product (ErrImageNotFound if absent)
	RemoveProductImage(ctx context.Context, id string, key string) (*Product, error)
}

type elasticSearchRepository struct {
	client *elasticsearch.Client
	index  string
}

type productDocument struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Price       float64 `json:"price"`
	// Object keys of the images, in display order
	Images []string `json:"images,omitempty"`
}

func (d productDocument) toProduct(id string) Product {
	images := make([]Image, len(d.Images))
	for i, key := range d.Images {
		images[i] = Image{Key: key}
	}
	return Product{ID: id, Name: d.Name, Description: d.Description, Price: d.Price, Images: images}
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
	return newElasticSearchRepository(ctx, url, defaultIndexName)
}

// newElasticSearchRepository allows using another index (integration tests use one per test)
func newElasticSearchRepository(ctx context.Context, url string, index string) (*elasticSearchRepository, error) {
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

	r := &elasticSearchRepository{
		client: client,
		index:  index,
	}
	if err := r.ensureIndex(ctx); err != nil {
		return nil, err
	}
	return r, nil
}

// indexDefinition configures text analysis for product search:
//   - lowercase + asciifolding: "Audífonos", "audifonos" and "AUDÍFONOS" match each other
//   - light_spanish stemmer: singular and plural match ("monitor" / "monitores")
var indexDefinition = map[string]interface{}{
	"settings": map[string]interface{}{
		"analysis": map[string]interface{}{
			"filter": map[string]interface{}{
				"spanish_light_stemmer": map[string]interface{}{
					"type":     "stemmer",
					"language": "light_spanish",
				},
			},
			"analyzer": map[string]interface{}{
				"product_text": map[string]interface{}{
					"type":      "custom",
					"tokenizer": "standard",
					"filter":    []string{"lowercase", "asciifolding", "spanish_light_stemmer"},
				},
			},
		},
	},
	"mappings": map[string]interface{}{
		"properties": map[string]interface{}{
			"name":        map[string]interface{}{"type": "text", "analyzer": "product_text"},
			"description": map[string]interface{}{"type": "text", "analyzer": "product_text"},
			"price":       map[string]interface{}{"type": "double"},
			"images":      imagesMapping,
		},
	},
}

// imagesMapping stores image keys without indexing them: they are only returned, never searched
var imagesMapping = map[string]interface{}{"type": "keyword", "index": false}

// ensureIndex creates the catalog index with its mapping if it does not exist yet.
// For an existing index only new fields are added to the mapping (changing
// analyzers requires a reindex).
func (r *elasticSearchRepository) ensureIndex(ctx context.Context) error {
	res, err := r.client.Indices.Exists(
		[]string{r.index},
		r.client.Indices.Exists.WithContext(ctx),
	)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode == http.StatusOK {
		return r.addImagesMapping(ctx)
	}

	body, err := json.Marshal(indexDefinition)
	if err != nil {
		return err
	}
	res, err = r.client.Indices.Create(
		r.index,
		r.client.Indices.Create.WithBody(bytes.NewReader(body)),
		r.client.Indices.Create.WithContext(ctx),
	)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	// Another instance may have created it in the meantime
	if res.IsError() && !strings.Contains(res.String(), "resource_already_exists_exception") {
		return fmt.Errorf("elasticsearch create index error: %s", res.String())
	}
	return nil
}

// addImagesMapping adds the images field to indexes created before it existed.
// Without it, the first image would create a dynamic text + keyword mapping.
func (r *elasticSearchRepository) addImagesMapping(ctx context.Context) error {
	body, err := json.Marshal(map[string]interface{}{
		"properties": map[string]interface{}{"images": imagesMapping},
	})
	if err != nil {
		return err
	}
	res, err := r.client.Indices.PutMapping(
		[]string{r.index},
		bytes.NewReader(body),
		r.client.Indices.PutMapping.WithContext(ctx),
	)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.IsError() {
		return fmt.Errorf("elasticsearch put mapping error: %s", res.String())
	}
	return nil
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
	for _, img := range product.Images {
		document.Images = append(document.Images, img.Key)
	}

	body, err := json.Marshal(document)
	if err != nil {
		return err
	}

	res, err := r.client.Index(
		r.index,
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
		r.index,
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

	p := result.Source.toProduct(id)
	return &p, nil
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

	// mget returns one document per requested id, so repeated ids would repeat products
	ids = uniqueStrings(ids)

	body, err := json.Marshal(map[string][]string{
		"ids": ids,
	})
	if err != nil {
		return nil, err
	}

	res, err := r.client.Mget(
		bytes.NewReader(body),
		r.client.Mget.WithIndex(r.index),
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

		products = append(products, p.toProduct(doc.ID))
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
			"query": query,
			// Matches in the name weigh more than matches in the description
			"fields": []string{"name^3", "description"},
			// Tolerate typos: exact for 1-3 letters, 1 edit for 4-6 ("laptp" -> "laptop"),
			// 2 edits from 7 letters on. Plain AUTO allows 2 edits at 6 letters, which is noisy
			// ("tablet" matched "tarjeta").
			"fuzziness": "AUTO:4,7",
			// The first letter must match, which avoids noisy fuzzy matches
			"prefix_length": 1,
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
		r.client.Search.WithIndex(r.index),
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
		products = append(products, hit.Source.toProduct(hit.ID))
	}

	return products, result.Hits.Total.Value, nil
}

// Scripts run atomically on the document, so concurrent updates cannot exceed
// the limit or lose an image. ctx.op = 'noop' leaves the document unchanged.
const (
	addImageScript = `
if (ctx._source.images == null) { ctx._source.images = new ArrayList(); }
if (ctx._source.images.contains(params.key) || ctx._source.images.size() >= params.max) {
  ctx.op = 'noop';
} else {
  ctx._source.images.add(params.key);
}`
	removeImageScript = `
if (ctx._source.images == null || !ctx._source.images.removeIf(k -> k == params.key)) {
  ctx.op = 'noop';
}`
)

func (r *elasticSearchRepository) AddProductImage(ctx context.Context, id string, key string, max int) (*Product, error) {
	p, changed, err := r.updateImages(ctx, id, addImageScript, map[string]interface{}{"key": key, "max": max})
	if err != nil {
		return nil, err
	}
	// Unchanged means the key was already there (nothing to do) or the product is full
	if !changed && !hasImage(p, key) {
		return nil, ErrTooManyImages
	}
	return p, nil
}

func (r *elasticSearchRepository) RemoveProductImage(ctx context.Context, id string, key string) (*Product, error) {
	p, changed, err := r.updateImages(ctx, id, removeImageScript, map[string]interface{}{"key": key})
	if err != nil {
		return nil, err
	}
	if !changed {
		return nil, ErrImageNotFound
	}
	return p, nil
}

// updateImages runs a script update and returns the resulting product and
// whether the document changed
func (r *elasticSearchRepository) updateImages(ctx context.Context, id string, script string, params map[string]interface{}) (*Product, bool, error) {
	body, err := json.Marshal(map[string]interface{}{
		"script": map[string]interface{}{"source": script, "lang": "painless", "params": params},
	})
	if err != nil {
		return nil, false, err
	}
	res, err := r.client.Update(
		r.index,
		id,
		bytes.NewReader(body),
		// Retried on version conflicts with other updates of the same product
		r.client.Update.WithRetryOnConflict(5),
		// Return the updated document
		r.client.Update.WithSource("true"),
		r.client.Update.WithContext(ctx),
	)
	if err != nil {
		return nil, false, err
	}
	defer res.Body.Close()

	// Missing document (document_missing_exception) or missing index
	if res.StatusCode == http.StatusNotFound {
		return nil, false, ErrNotFound
	}
	if res.IsError() {
		return nil, false, fmt.Errorf("elasticsearch update error: %s", res.String())
	}

	var result struct {
		Result string `json:"result"`
		Get    struct {
			Source productDocument `json:"_source"`
		} `json:"get"`
	}
	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		return nil, false, err
	}
	p := result.Get.Source.toProduct(id)
	return &p, result.Result == "updated", nil
}

func hasImage(p *Product, key string) bool {
	for _, img := range p.Images {
		if img.Key == key {
			return true
		}
	}
	return false
}

// uniqueStrings removes repeated values, keeping the first occurrence order
func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

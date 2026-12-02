package testutil

import (
	"net/http"
	"testing"
	"time"
)

// TempElasticsearchIndex returns a unique index name and deletes that index when
// the test ends. The test is skipped if Elasticsearch is not reachable (failed if
// REQUIRE_INTEGRATION_DBS is set).
func TempElasticsearchIndex(t *testing.T, esURL string) string {
	t.Helper()

	client := &http.Client{Timeout: 5 * time.Second}
	res, err := client.Get(esURL)
	if err != nil {
		unreachable(t, "Elasticsearch not reachable at %s (start it with docker compose up -d): %v", esURL, err)
	}
	res.Body.Close()

	index := "test_catalog_" + RandomSuffix(t)
	t.Cleanup(func() {
		req, err := http.NewRequest(http.MethodDelete, esURL+"/"+index, nil)
		if err != nil {
			t.Error(err)
			return
		}
		res, err := client.Do(req)
		if err != nil {
			t.Errorf("deleting index %s: %v", index, err)
			return
		}
		res.Body.Close()
	})
	return index
}

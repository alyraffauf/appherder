package updates

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLayaChoiceStaysWithinCandidates(t *testing.T) {
	candidates := []GitHubCandidate{
		{Repository: "publisher/app", Asset: "App-22.AppImage"},
		{Repository: "publisher/app", Asset: "App-24.AppImage"},
	}
	for _, tc := range []struct {
		response    string
		probability float64
		index       int
		wantErr     bool
	}{
		{"2", 0.91, 1, false},
		{"1", 0.63, -1, false},
		{"undetermined", 0.64, -1, false},
		{"https://example.org/download", 0.95, -1, true},
		{"3", 0.95, -1, true},
		{"2", 1.5, -1, true},
	} {
		t.Run(tc.response, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body layaRequest
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if r.Method != http.MethodPost || body.Model != "laya:en" || len(body.Questions["upstream"].Criteria) != 3 {
					t.Errorf("unexpected Ollaya request: %+v", body)
				}
				fmt.Fprintf(w, `{"answers":{"upstream":{"choice":%q,"probabilities":{%q:%f}}}}`,
					tc.response, tc.response, tc.probability)
			}))
			defer server.Close()

			index, err := suggestWithLaya(context.Background(), server.URL, "laya:en", "App.AppImage", candidates)
			if index != tc.index || (err != nil) != tc.wantErr {
				t.Fatalf("suggestWithLaya() = (%d, %v), want index %d and error %v", index, err, tc.index, tc.wantErr)
			}
		})
	}
}

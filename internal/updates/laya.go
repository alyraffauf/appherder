package updates

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

const MaxLayaCandidates = 8

// Suppress weak suggestions.
const minLayaChoiceProbability = 0.80

// Only the explicitly requested local backend sees the model input.
var layaClient = &http.Client{
	Transport: &http.Transport{},
	Timeout:   2 * time.Minute,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type layaChoice struct {
	Type         string            `json:"type"`
	Instructions string            `json:"instructions"`
	Criteria     map[string]string `json:"criteria"`
}

type layaRequest struct {
	Model     string                `json:"model"`
	State     string                `json:"state"`
	Questions map[string]layaChoice `json:"questions"`
}

// SuggestWithLaya returns a candidate index or -1 when the model abstains.
func SuggestWithLaya(ctx context.Context, model, filename string, candidates []GitHubCandidate) (int, error) {
	return suggestWithLaya(ctx, "http://127.0.0.1:11435/v1/systemone", model, filename, candidates)
}

func suggestWithLaya(ctx context.Context, endpoint, model, filename string, candidates []GitHubCandidate) (int, error) {
	const question = "upstream"
	criteria := map[string]string{"undetermined": "Publisher or build variant cannot be determined from the filename"}
	for i, candidate := range candidates {
		criteria[strconv.Itoa(i+1)] = candidate.Repository + " / " + candidate.Asset
	}
	payload, err := json.Marshal(layaRequest{
		Model: model,
		State: "Installed AppImage filename: " + filename,
		Questions: map[string]layaChoice{question: {
			Type:         "choice",
			Instructions: "Which candidate is supported by the filename as the same publisher and build variant? Choose undetermined if a comparable variant or publisher cannot be identified.",
			Criteria:     criteria,
		}},
	})
	if err != nil {
		return -1, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return -1, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := layaClient.Do(req)
	if err != nil {
		return -1, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return -1, fmt.Errorf("Ollaya returned %s", resp.Status)
	}

	type choiceResponse struct {
		Answers map[string]struct {
			Choice        string             `json:"choice"`
			Probabilities map[string]float64 `json:"probabilities"`
		} `json:"answers"`
	}
	answer, err := decodeJSON[choiceResponse](resp.Body, "decode Ollaya choice")
	if err != nil {
		return -1, err
	}
	selection := answer.Answers[question]
	if selection.Choice == "undetermined" {
		return -1, nil
	}
	index, err := strconv.Atoi(selection.Choice)
	if err != nil || index < 1 || index > len(candidates) {
		return -1, fmt.Errorf("Ollaya returned an invalid candidate ID")
	}
	probability, ok := selection.Probabilities[selection.Choice]
	if !ok || probability < 0 || probability > 1 {
		return -1, fmt.Errorf("Ollaya returned an invalid candidate probability")
	}
	if probability < minLayaChoiceProbability {
		return -1, nil
	}
	return index - 1, nil
}

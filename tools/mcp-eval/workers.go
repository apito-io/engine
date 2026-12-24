package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
)

// Cloudflare Workers AI through its OpenAI-compatible endpoint, with the
// token the engine assistant uses (Keychain CF_AI_API_TOKEN).

func workersCreds(ctx context.Context) (account, token string, err error) {
	token, err = keychain("CF_AI_API_TOKEN")
	if err != nil {
		return "", "", err
	}
	if account = strings.TrimSpace(os.Getenv("CF_AI_ACCOUNT_ID")); account != "" {
		return account, token, nil
	}
	if a, kerr := keychain("CF_AI_ACCOUNT_ID"); kerr == nil {
		return a, token, nil
	}
	var out struct {
		Result []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"result"`
	}
	if err := cfGET(ctx, token, "https://api.cloudflare.com/client/v4/accounts?per_page=50", &out); err != nil {
		return "", "", fmt.Errorf("find account: %w", err)
	}
	if len(out.Result) != 1 {
		return "", "", fmt.Errorf("token sees %d accounts; set CF_AI_ACCOUNT_ID", len(out.Result))
	}
	return out.Result[0].ID, token, nil
}

func cfGET(ctx context.Context, token, url string, out any) error {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := httpLLM.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func newWorkers(model string) (Provider, error) {
	account, token, err := workersCreds(context.Background())
	if err != nil {
		return nil, err
	}
	return &openaiCompat{label: "workers:" + model, base: "https://api.cloudflare.com/client/v4/accounts/" + account + "/ai/v1", model: model, key: token}, nil
}

// listWorkersModels prints text-generation models that support function
// calling, cheapest first, with their listed price per million tokens.
func listWorkersModels(ctx context.Context) {
	account, token, err := workersCreds(ctx)
	if err != nil {
		fmt.Println("# workers:", err)
		return
	}
	type row struct {
		id, price string
		in, out   float64
	}
	var rows []row
	for page := 1; page <= 5; page++ {
		var out struct {
			Result []struct {
				Name       string `json:"name"`
				Properties []struct {
					Key   string          `json:"property_id"`
					Value json.RawMessage `json:"value"`
				} `json:"properties"`
			} `json:"result"`
		}
		url := fmt.Sprintf("https://api.cloudflare.com/client/v4/accounts/%s/ai/models/search?task=Text%%20Generation&per_page=100&page=%d", account, page)
		if err := cfGET(ctx, token, url, &out); err != nil {
			fmt.Println("# workers:", err)
			return
		}
		if len(out.Result) == 0 {
			break
		}
		for _, m := range out.Result {
			tools, r := false, row{id: m.Name}
			for _, p := range m.Properties {
				switch p.Key {
				case "function_calling":
					tools = strings.Contains(string(p.Value), "true")
				case "price":
					var prices []struct {
						Unit  string  `json:"unit"`
						Price float64 `json:"price"`
					}
					_ = json.Unmarshal(p.Value, &prices)
					for _, pr := range prices {
						if strings.Contains(pr.Unit, "input") {
							r.in = pr.Price
						} else if strings.Contains(pr.Unit, "output") {
							r.out = pr.Price
						}
					}
				}
			}
			if tools {
				rows = append(rows, r)
			}
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].in+rows[i].out < rows[j].in+rows[j].out })
	for _, r := range rows {
		fmt.Printf("workers:%-55s in $%.3f  out $%.3f per M\n", r.id, r.in, r.out)
	}
}

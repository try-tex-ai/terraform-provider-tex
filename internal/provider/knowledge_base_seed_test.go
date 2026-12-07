package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func marketConfig(seed string) string {
	return fmt.Sprintf(`
resource "tex_knowledge_base" "market" {
  name        = "market"
  description = "What we know about our market."
  %s

  curator {
    model          = "claude-opus-5-5"
    tokens_per_day = 2500000
  }
}
`, seed)
}

// call sends one request to the backend's API and answers its body.
func (b backend) call(t *testing.T, method, path string, in any) []byte {
	t.Helper()
	var body io.Reader
	if in != nil {
		raw, _ := json.Marshal(in)
		body = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, b.url+path, body)
	req.Header.Set("Authorization", "Bearer "+b.key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusNotFound {
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, out)
	}
	return out
}

func (b backend) head(t *testing.T, kb string) int64 {
	var r struct {
		Revisions []struct {
			Revision int64 `json:"revision"`
		} `json:"revisions"`
	}
	if err := json.Unmarshal(b.call(t, http.MethodGet, "/v1/knowledge-bases/"+kb+"/revisions", nil), &r); err != nil || len(r.Revisions) == 0 {
		t.Fatalf("no head for %s: %v", kb, err)
	}
	return r.Revisions[0].Revision
}

// pagesAre checks each page's text at head; nil means no page there.
func (b backend) pagesAre(t *testing.T, want map[string]*string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		n := b.head(t, "market")
		for p, w := range want {
			got := b.call(t, http.MethodGet, fmt.Sprintf("/v1/knowledge-bases/market/revisions/%d/pages/%s", n, url.PathEscape(p)), nil)
			switch {
			case w == nil && got != nil:
				return fmt.Errorf("%s: want no page, got %q", p, got)
			case w != nil && (got == nil || string(got) != *w):
				return fmt.Errorf("%s: want %q, got %q", p, *w, got)
			}
		}
		return nil
	}
}

// edit is a person's edit of a page in the console, between applies.
func (b backend) edit(t *testing.T, p, text string) func() {
	return func() {
		b.call(t, http.MethodPut, "/v1/knowledge-bases/market/pages/"+p,
			map[string]any{"base": b.head(t, "market"), "content": text, "message": "by hand"})
	}
}

func s(v string) *string { return &v }

// A seed writes its pages on create, updates only those still as it left
// them, never shows a curator's edit as drift, and leaves its pages when
// it is dropped.
func TestKnowledgeBaseSeed(t *testing.T) {
	eachBackend(t, func(t *testing.T, b backend) {
		b.test(t, resource.TestCase{
			Steps: []resource.TestStep{
				{
					Config: b.config(marketConfig(`seed = { "watchlist.md" = "Initech, Globex", "questions.md" = "1. Who watches competitors?" }`)),
					Check: b.pagesAre(t, map[string]*string{
						"watchlist.md": s("Initech, Globex"), "questions.md": s("1. Who watches competitors?"), "globex.md": nil,
					}),
				},
				{
					PreConfig: b.edit(t, "watchlist.md", "Initech, Globex, Umbrella (the team's)"),
					Config:    b.config(marketConfig(`seed = { "watchlist.md" = "Initech", "questions.md" = "1. Who watches competitors?\n2. Who tracks pricing?", "globex.md" = "# Globex" }`)),
					Check: b.pagesAre(t, map[string]*string{
						"watchlist.md": s("Initech, Globex, Umbrella (the team's)"),
						"questions.md": s("1. Who watches competitors?\n2. Who tracks pricing?"),
						"globex.md":    s("# Globex"),
					}),
				},
				{
					PreConfig: b.edit(t, "globex.md", "# Globex\n\nLaunched a free tier."),
					Config:    b.config(marketConfig(`seed = { "watchlist.md" = "Initech", "questions.md" = "1. Who watches competitors?\n2. Who tracks pricing?", "globex.md" = "# Globex" }`)),
					ConfigPlanChecks: resource.ConfigPlanChecks{
						PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
					},
				},
				{
					Config: b.config(marketConfig(``)),
					Check: b.pagesAre(t, map[string]*string{
						"globex.md": s("# Globex\n\nLaunched a free tier."), "questions.md": s("1. Who watches competitors?\n2. Who tracks pricing?"),
					}),
				},
			},
		})
	})
}

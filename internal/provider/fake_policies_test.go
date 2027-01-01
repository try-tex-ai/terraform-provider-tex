package provider

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

// policyKey is one policy: agent is "" for every agent's.
type policyKey struct{ server, tool, agent string }

func (f *fakeGlen) policyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/tool-policies", f.getPolicies)
	mux.HandleFunc("PUT /api/tool-policies/{server}/{tool}", f.putPolicy)
	mux.HandleFunc("GET /v1/webhooks/{source}", f.getWebhook)
	mux.HandleFunc("PUT /v1/webhooks/{source}/secret", f.putWebhookSecret)
	mux.HandleFunc("DELETE /v1/webhooks/{source}/secret", f.deleteWebhookSecret)
}

// getPolicies lists them by tool, then function, as Tex does.
func (f *fakeGlen) getPolicies(w http.ResponseWriter, _ *http.Request) {
	all := []tex.ToolPolicy{}
	for _, p := range f.policies {
		all = append(all, p)
	}
	slices.SortFunc(all, func(a, b tex.ToolPolicy) int {
		return strings.Compare(a.Server+"\x00"+a.Tool+"\x00"+deref(a.Agent), b.Server+"\x00"+b.Tool+"\x00"+deref(b.Agent))
	})
	answer(w, all)
}

func (f *fakeGlen) putPolicy(w http.ResponseWriter, r *http.Request) {
	server, tool := r.PathValue("server"), r.PathValue("tool")
	own := server == "tex" && (tool == "add_tasks" || tool == "handoff")
	if f.liveTool(server) == nil && !own {
		fail(w, http.StatusNotFound, "no tool named "+server)
		return
	}
	var body struct {
		Policy *string `json:"policy"`
		Agent  *string `json:"agent"`
	}
	raw, _ := io.ReadAll(r.Body)
	if err := strictJSON(raw, &body); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Agent != nil {
		id := f.meant(*body.Agent)
		body.Agent = &id
	}
	key := policyKey{server, tool, deref(body.Agent)}
	if body.Agent != nil && body.Policy != nil && !own && !f.agentUses(*body.Agent, server) {
		fail(w, http.StatusBadRequest, "agent "+lastPart(*body.Agent)+" does not use the tool "+server)
		return
	}
	switch {
	case body.Policy == nil:
		delete(f.policies, key)
	case slices.Contains(toolPolicies, *body.Policy):
		f.policies[key] = tex.ToolPolicy{Server: server, Tool: tool, Agent: body.Agent, Policy: *body.Policy, SetBy: "terraform-admin@example.com", SetAt: "2026-11-29T12:00:00Z"}
	default:
		raw, _ := json.Marshal(*body.Policy)
		fail(w, http.StatusBadRequest, "policy "+string(raw)+" is not auto, approve or never")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// webhookSources are Tex's: anything else is a 404.
var webhookSources = []string{"github", "stripe", "hook"}

func sourceOf(w http.ResponseWriter, r *http.Request) (string, bool) {
	source := r.PathValue("source")
	if !slices.Contains(webhookSources, source) {
		fail(w, http.StatusNotFound, "no webhook "+source)
		return "", false
	}
	return source, true
}

func (f *fakeGlen) getWebhook(w http.ResponseWriter, r *http.Request) {
	source, ok := sourceOf(w, r)
	if !ok {
		return
	}
	secret := map[string]any{"set": false, "settable": true}
	if f.webhookSecrets[source] != "" {
		secret = map[string]any{"set": true, "settable": true, "set_by": "terraform-admin@example.com", "set_at": "2026-11-29T12:00:00Z"}
	}
	answer(w, map[string]any{"path": "/webhooks/" + source + "/00000000-0000-0000-0000-000000000001", "content_type": "application/json", "secret": secret})
}

// putWebhookSecret keeps Tex's rule for a secret.
func (f *fakeGlen) putWebhookSecret(w http.ResponseWriter, r *http.Request) {
	source, ok := sourceOf(w, r)
	if !ok {
		return
	}
	var body struct {
		Secret string `json:"secret"`
	}
	raw, _ := io.ReadAll(r.Body)
	if json.Unmarshal(raw, &body) != nil {
		fail(w, http.StatusBadRequest, `the body is JSON {"secret": "<the secret>"}`)
		return
	}
	body.Secret = strings.TrimSpace(body.Secret)
	if v := body.Secret; len(v) < 16 || len(v) > 256 || strings.ContainsFunc(v, func(c rune) bool { return c <= ' ' || c > '~' }) {
		fail(w, http.StatusBadRequest, "a webhook secret is 16 to 256 printable characters with no spaces")
		return
	}
	if source == "stripe" && !strings.HasPrefix(body.Secret, "whsec_") {
		fail(w, http.StatusBadRequest, "a Stripe webhook's signing secret starts with whsec_; Stripe shows it on the webhook's page in its Dashboard")
		return
	}
	f.webhookSecrets[source] = body.Secret
	w.WriteHeader(http.StatusNoContent)
}

func (f *fakeGlen) deleteWebhookSecret(w http.ResponseWriter, r *http.Request) {
	source, ok := sourceOf(w, r)
	if !ok {
		return
	}
	delete(f.webhookSecrets, source)
	w.WriteHeader(http.StatusNoContent)
}

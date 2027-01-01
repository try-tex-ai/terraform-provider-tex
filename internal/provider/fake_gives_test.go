package provider

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

// gift is that a project, by id, or a role has one thing.
type gift struct{ to, kind, thing string }

// The fake's project access: nil while the org's is off. A thing with no role
// but a knowledge base is the admins' alone.
type fakeAccess struct {
	projects map[gift]bool
	roles    map[gift]bool
	// The projects that have every one of a kind, as some did before access.
	all map[gift]bool
}

func (f *fakeGlen) accessRoutes(mux *http.ServeMux) {
	mux.HandleFunc("PUT /v1/projects/{to}/has/{kind}/{thing...}", f.give)
	mux.HandleFunc("DELETE /v1/projects/{to}/has/{kind}/{thing...}", f.take)
	mux.HandleFunc("PUT /v1/roles/{to}/has/{kind}/{thing...}", f.giveRole)
	mux.HandleFunc("DELETE /v1/roles/{to}/has/{kind}/{thing...}", f.takeRole)
	mux.HandleFunc("GET /v1/access/{kind}/{thing...}", func(w http.ResponseWriter, r *http.Request) {
		g := giftOf(r)
		if f.access == nil {
			fail(w, http.StatusConflict, "project access is off")
			return
		}
		if !f.there(g) {
			fail(w, http.StatusNotFound, "no such thing")
			return
		}
		roles := []string{}
		for has := range f.access.roles {
			if has.kind == g.kind && has.thing == g.thing {
				roles = append(roles, has.to)
			}
		}
		slices.Sort(roles)
		answer(w, map[string][]string{"roles": roles})
	})
}

func giftOf(r *http.Request) gift {
	return gift{r.PathValue("to"), r.PathValue("kind"), r.PathValue("thing")}
}

func (f *fakeGlen) there(g gift) bool {
	switch name, feed := strings.CutPrefix(g.thing, tex.FeedSource); {
	case g.kind == tex.KindKnowledgeBase:
		return f.liveKnowledgeBase(g.thing)
	case g.kind == tex.KindTool:
		return f.liveTool(g.thing) != nil
	case feed:
		return f.liveFeed(name)
	}
	return true
}

func (f *fakeGlen) liveProject(id string) bool {
	return !f.archived[id] && (id == tex.General || f.projects[id] != "")
}

func (f *fakeGlen) give(w http.ResponseWriter, r *http.Request) {
	g := giftOf(r)
	switch {
	case !f.liveProject(g.to) || !f.there(g):
		fail(w, http.StatusNotFound, "the org has no "+g.kind+" "+g.thing)
	case f.has(g):
		w.WriteHeader(http.StatusNoContent)
	case g.kind != tex.KindKnowledgeBase && !f.access.roles[gift{"member", g.kind, g.thing}]:
		fail(w, http.StatusBadRequest, "no role of this project has "+g.kind+" "+g.thing)
	default:
		f.access.projects[g] = true
		w.WriteHeader(http.StatusNoContent)
	}
}

func (f *fakeGlen) has(g gift) bool {
	return f.access.projects[g] || f.access.all[gift{to: g.to, kind: g.kind}]
}

func (f *fakeGlen) take(w http.ResponseWriter, r *http.Request) {
	g := giftOf(r)
	if !f.liveProject(g.to) {
		fail(w, http.StatusNotFound, "no such project")
		return
	}
	if f.access.all[gift{to: g.to, kind: g.kind}] {
		fail(w, http.StatusConflict, "this project has every "+g.kind)
		return
	}
	for name, a := range f.agents {
		if !a.deleted && a.spec.Project == g.to && slices.Contains(uses(a.spec), gift{kind: g.kind, thing: g.thing}) {
			fail(w, http.StatusConflict, fmt.Sprintf("agents of this project use a %s it would not have: %s uses %s", g.kind, lastPart(name), g.thing))
			return
		}
	}
	delete(f.access.projects, g)
	w.WriteHeader(http.StatusNoContent)
}

func (f *fakeGlen) giveRole(w http.ResponseWriter, r *http.Request) {
	g := giftOf(r)
	if g.to != "member" && f.roles[g.to] == nil || !f.there(g) {
		fail(w, http.StatusNotFound, "no such role or thing")
		return
	}
	f.access.roles[g] = true
	w.WriteHeader(http.StatusNoContent)
}

func (f *fakeGlen) takeRole(w http.ResponseWriter, r *http.Request) {
	delete(f.access.roles, giftOf(r))
	w.WriteHeader(http.StatusNoContent)
}

// uses is what spec needs its project to have.
func uses(spec tex.AgentSpec) (all []gift) {
	add := func(kind, thing string) { all = append(all, gift{kind: kind, thing: thing}) }
	if spec.KnowledgeBase != nil {
		add(tex.KindKnowledgeBase, *spec.KnowledgeBase)
	}
	if spec.AlsoReads != nil {
		for _, name := range *spec.AlsoReads {
			add(tex.KindKnowledgeBase, name)
		}
	}
	for _, t := range spec.Tools.MCP {
		add(tex.KindTool, t.Server)
	}
	for _, t := range spec.Trigger {
		switch {
		case t.Feed != nil:
			add(tex.KindSource, tex.FeedSource+*t.Feed)
		case t.Webhook != nil:
			source, _, _ := strings.Cut(*t.Webhook, ":")
			add(tex.KindSource, source)
		case t.Mail != nil:
			add(tex.KindSource, "mail")
		case t.Slack != nil:
			add(tex.KindSlackChannel, *t.Slack)
		}
	}
	if spec.Notify != nil && spec.Notify.Slack != nil {
		add(tex.KindSlackChannel, spec.Notify.Slack.Channel)
		for _, p := range spec.Notify.Slack.PostTo {
			add(tex.KindSlackChannel, p.Channel)
		}
	}
	return all
}

// lacks says what spec uses that project, by id, does not have.
func (f *fakeGlen) lacks(spec tex.AgentSpec, project string) (all []string) {
	if f.access == nil {
		return nil
	}
	for _, g := range uses(spec) {
		// A feed the org did not add is one Tex gives every org.
		if name, ok := strings.CutPrefix(g.thing, "feed/"); ok && f.feeds[name] == nil {
			continue
		}
		if g.to = project; !f.has(g) {
			all = append(all, fmt.Sprintf("the project does not have %s %s", g.kind, g.thing))
		}
	}
	return all
}

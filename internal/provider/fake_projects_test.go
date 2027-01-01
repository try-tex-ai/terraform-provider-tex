package provider

import (
	"net/http"
	"strings"

	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

// projectID is the id of the project named, by name or id, or "" when the
// org has none such or named is "".
func (f *fakeGlen) projectID(named string) string {
	if strings.EqualFold(named, tex.General) {
		return tex.General
	}
	for id, name := range f.projects {
		if id == named || named != "" && strings.EqualFold(name, named) {
			return id
		}
	}
	return ""
}

// named is spec as Tex answers it: its project by name, and none for General.
func (f *fakeGlen) named(spec tex.AgentSpec) tex.AgentSpec {
	if spec.Project == tex.General {
		spec.Project = ""
	} else {
		spec.Project = f.projects[spec.Project]
	}
	return spec
}

func (f *fakeGlen) getProject(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if f.access != nil && f.liveProject(id) {
		has := map[string]any{"id": id, "name": f.projects[id]}
		for key, kind := range map[string]string{"knowledge_bases": tex.KindKnowledgeBase, "tools": tex.KindTool, "sources": tex.KindSource, "slack_channels": tex.KindSlackChannel} {
			its := []string{}
			for g := range f.access.projects {
				if g.to == id && g.kind == kind {
					its = append(its, g.thing)
				}
			}
			has[key] = its
			if f.access.all[gift{to: id, kind: kind}] {
				has[key] = "all"
			}
		}
		answer(w, has)
		return
	}
	name, ok := f.projects[id]
	if !ok || f.captainsOff {
		fail(w, http.StatusNotFound, "no project "+id)
		return
	}
	answer(w, tex.Project{ID: id, Name: name})
}

package provider

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

func (f *fakeGlen) repositoryRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/projects", func(w http.ResponseWriter, _ *http.Request) {
		all := []tex.Project{{ID: tex.General, Name: "General"}}
		for id, name := range f.projects {
			if f.archived[id] {
				continue
			}
			all = append(all, tex.Project{ID: id, Name: name})
		}
		answer(w, all)
	})
	mux.HandleFunc("GET /v1/projects/{id}/repositories", func(w http.ResponseWriter, r *http.Request) {
		if f.projects[r.PathValue("id")] == "" {
			fail(w, http.StatusNotFound, "no such project")
			return
		}
		if f.archived[r.PathValue("id")] {
			fail(w, http.StatusConflict, "the project is archived")
			return
		}
		answer(w, tex.ProjectRepositories{Repositories: f.repositories[r.PathValue("id")]})
	})
	mux.HandleFunc("PUT /v1/projects/{id}/repositories", func(w http.ResponseWriter, r *http.Request) {
		var body tex.ProjectRepositories
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Repositories == nil {
			fail(w, http.StatusBadRequest, "repositories is a list")
			return
		}
		if f.orgRepositories == nil {
			fail(w, http.StatusConflict, "The org has picked no GitHub repositories. An owner of the GitHub account ticks them in Settings, under GitHub.")
			return
		}
		for i, asked := range body.Repositories {
			found := false
			for name, most := range f.orgRepositories {
				if strings.EqualFold(name, asked.Name) {
					if asked.Level == tex.Writes && most == tex.Reads {
						fail(w, http.StatusBadRequest, "The org only reads "+name+".")
						return
					}
					body.Repositories[i].Name, found = name, true
				}
			}
			if !found {
				fail(w, http.StatusBadRequest, "the org does not have "+asked.Name)
				return
			}
		}
		f.repositories[r.PathValue("id")] = body.Repositories
		answer(w, body)
	})
}

package provider

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

// putProject is a save of what a project gives its agents, which is all that
// the provider changes of one.
func (f *fakeGlen) putProject(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id != tex.General && f.projects[id] == "" {
		fail(w, http.StatusNotFound, "no project "+id)
		return
	}
	if f.archived[id] {
		fail(w, http.StatusConflict, "the project "+f.projects[id]+" is archived: bring it back first")
		return
	}
	var body struct {
		Shared tex.SharedEdit `json:"shared"`
	}
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&body); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	now, edit := f.shared[id], body.Shared
	if edit.Over != nil && *edit.Over != now.Version {
		fail(w, http.StatusConflict, "someone saved these settings since")
		return
	}
	if edit.Instructions != nil {
		now.Instructions = strings.TrimSpace(*edit.Instructions)
	}
	if edit.Notify != nil {
		named, msg := f.notifyMembers(tex.AgentSpec{Notify: edit.Notify})
		if msg != "" {
			fail(w, http.StatusBadRequest, msg)
			return
		}
		now.Notify = named.Notify
		if e := now.Notify.Email; e != nil && len(e.To) == 0 && len(e.On) == 0 {
			now.Notify = &tex.Notify{Slack: now.Notify.Slack}
		}
		if now.Notify.Email == nil && now.Notify.Slack == nil {
			now.Notify = nil
		}
	}
	if edit.Skills != nil {
		now.Skills = *edit.Skills
	}
	now.Version++
	if f.shared == nil {
		f.shared = map[string]tex.SharedSettings{}
	}
	f.shared[id] = now
	answer(w, f.projectOf(id))
}

// projectOf is the project as Tex answers it, without what it has.
func (f *fakeGlen) projectOf(id string) map[string]any {
	name := f.projects[id]
	if name == "" {
		name = "General"
	}
	its := map[string]any{"id": id, "name": name}
	if s, ok := f.shared[id]; ok {
		its["shared"] = s
	}
	if f.archived[id] {
		its["archived"] = map[string]string{"by": "boss"}
	}
	return its
}

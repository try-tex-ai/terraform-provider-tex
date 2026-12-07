package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"

	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

// seedKnowledgeBase answers as Tex's PUT /v1/knowledge-bases/{name}/seed:
// a page is written when it is missing or empty and never seeded, updated while it
// has the text a seed last wrote, and otherwise left as it is.
func (f *fakeGlen) seedKnowledgeBase(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !f.liveKnowledgeBase(name) {
		fail(w, http.StatusNotFound, "no knowledge base named "+name)
		return
	}
	var seed tex.Seed
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&seed); err != nil || seed.Pages == nil {
		fail(w, http.StatusBadRequest, fmt.Sprintf("invalid seed: %v", err))
		return
	}
	kb := f.knowledge_bases[name]
	out := tex.Seeded{Added: []string{}, Updated: []string{}, Unchanged: []string{}, Kept: []string{}, Gone: []string{}}
	paths := make([]string, 0, len(seed.Pages))
	for p := range seed.Pages {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	wrote := false
	for _, p := range paths {
		text := seed.Pages[p]
		now, has := kb.pages[p]
		last, seeded := kb.seeded[p]
		if !seeded && now == "" {
			has = false
		}
		switch {
		case has && now == text:
			out.Unchanged = append(out.Unchanged, p)
		case !seeded && !has:
			out.Added = append(out.Added, p)
			kb.pages[p], wrote = text, true
		case seeded && has && now == last:
			out.Updated = append(out.Updated, p)
			kb.pages[p], wrote = text, true
		case seeded && !has:
			out.Gone = append(out.Gone, p)
		default:
			out.Kept = append(out.Kept, p)
		}
	}
	if wrote {
		kb.head++
		out.Revision = &kb.head
	}
	for _, p := range append(append(append([]string{}, out.Added...), out.Updated...), out.Unchanged...) {
		kb.seeded[p] = seed.Pages[p]
	}
	answer(w, out)
}

// putPage is a person's edit of one page, as Tex's PUT .../pages/{path}.
func (f *fakeGlen) putPage(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !f.liveKnowledgeBase(name) {
		fail(w, http.StatusNotFound, "no knowledge base named "+name)
		return
	}
	var edit struct {
		Base    int64   `json:"base"`
		Content *string `json:"content"`
		Message string  `json:"message"`
	}
	if err := json.NewDecoder(r.Body).Decode(&edit); err != nil || edit.Content == nil {
		fail(w, http.StatusBadRequest, "a page put needs its content")
		return
	}
	kb := f.knowledge_bases[name]
	kb.pages[r.PathValue("path")] = *edit.Content
	kb.head++
	answer(w, map[string]int64{"revision": kb.head})
}

func (f *fakeGlen) revisions(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !f.liveKnowledgeBase(name) {
		fail(w, http.StatusNotFound, "no knowledge base named "+name)
		return
	}
	answer(w, map[string]any{"revisions": []map[string]int64{{"revision": f.knowledge_bases[name].head}}})
}

// getPage answers the page at head, whatever revision is asked for: the
// tests read only head.
func (f *fakeGlen) getPage(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !f.liveKnowledgeBase(name) {
		fail(w, http.StatusNotFound, "no knowledge base named "+name)
		return
	}
	text, ok := f.knowledge_bases[name].pages[r.PathValue("path")]
	if !ok {
		fail(w, http.StatusNotFound, "no page "+r.PathValue("path"))
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	_, _ = w.Write([]byte(text))
}

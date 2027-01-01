package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

// captainIn is a captain, in project unless that is "", that gives no work.
func captainIn(label, project, instructions string) string {
	if project != "" {
		project = fmt.Sprintf("project = %q", project)
	}
	return fmt.Sprintf(`
resource "tex_agent" %[1]q {
  name         = "captain"
  instructions = %[2]q
  model        = "claude-opus-5-5"
  %[3]s
}

resource "tex_tool_policy" %[1]q {
  tool     = "tex"
  function = "add_tasks"
  agent    = tex_agent.%[1]s.id
  policy   = "never"
}
`, label, instructions, project)
}

// captains checks that Tex has these captains and no other: what each is told,
// by its id.
func (b backend) captains(want map[string]string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		all, err := b.api.Agents(context.Background())
		if err != nil {
			return err
		}
		got := map[string]string{}
		for _, a := range all {
			at, err := b.api.GetAgent(context.Background(), a.ID)
			if err != nil {
				return err
			}
			got[a.ID] = at.Spec.Instructions
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			return fmt.Errorf("Tex has the agents %v, want %v", got, want)
		}
		return nil
	}
}

func TestTwoProjectsEachHaveAnAgentOfOneName(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		its := b.withProjects(t) + ".captain"
		generals := captainIn("general", "", "General's")
		both := b.config(generals + captainIn("security", "Security", "Security's"))
		b.test(t, resource.TestCase{Steps: []resource.TestStep{
			{Config: b.config(generals), Check: b.captains(map[string]string{"general.captain": "General's"})},
			{Config: both, Check: b.captains(map[string]string{"general.captain": "General's", its: "Security's"})},
			{Config: both, ConfigPlanChecks: noChange()},
			{
				Config: b.config(generals + captainIn("security", "Security", "changed")),
				Check:  b.captains(map[string]string{"general.captain": "General's", its: "changed"}),
			},
			{ResourceName: "tex_agent.security", ImportState: true, ImportStateId: "security/captain", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"project"}},
			{ResourceName: "tex_agent.security", ImportState: true, ImportStateId: its, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"project"}},
			{ResourceName: "tex_agent.general", ImportState: true, ImportStateId: "captain", ImportStateVerify: true},
			{ResourceName: "tex_agent.general", ImportState: true, ImportStateId: "general/captain", ImportStateVerify: true},
			{Config: b.config(generals), Check: b.captains(map[string]string{"general.captain": "General's"})},
			{Config: b.config(generals), ConfigPlanChecks: noChange()},
		}})
	})
}

// A name that holds a project once made an agent whose state then held
// General's of that name, which the next apply deleted.
func TestANameThatHoldsAProjectIsRefused(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		id := b.withProjects(t)
		generals := captainIn("general", "", "General's")
		steps := []resource.TestStep{{Config: b.config(generals)}}
		for _, name := range []string{"Security/captain", id + ".captain", "general/captain", "general.captain"} {
			project := name[:strings.LastIndexAny(name, "./")]
			wrong := generals + fmt.Sprintf(`
resource "tex_agent" "wrong" {
  name         = %q
  instructions = "wrong"
  model        = "claude-opus-5-5"
}
`, name)
			steps = append(steps, resource.TestStep{
				Config: b.config(wrong), PlanOnly: true,
				ExpectError: regexp.MustCompile(`name\s+=\s+"captain"\s+and\s+project\s+=\s+"` + regexp.QuoteMeta(project) + `"`),
			})
		}
		// A name known only at apply.
		late := generals + fmt.Sprintf(`
resource "terraform_data" "name" {
  input = %q
}

resource "tex_agent" "wrong" {
  name         = terraform_data.name.output
  instructions = "wrong"
  model        = "claude-opus-5-5"
}
`, id+".captain")
		steps = append(steps,
			resource.TestStep{Config: b.config(late), ExpectError: regexp.MustCompile(`The project goes in project`)},
			resource.TestStep{Config: b.config(generals), Check: b.captains(map[string]string{"general.captain": "General's"})},
		)
		b.test(t, resource.TestCase{Steps: steps})
	})
}

// held is a state of the agent resource as m says it.
func held(t *testing.T, r fwresource.Resource, m agentModel) tfsdk.State {
	var s fwresource.SchemaResponse
	r.Schema(t.Context(), fwresource.SchemaRequest{}, &s)
	m.AllowedMessageSenders = nil
	state := tfsdk.State{Schema: s.Schema}
	if diags := state.Set(t.Context(), m); diags.HasError() {
		t.Fatal(diags)
	}
	return state
}

// A state whose agent is gone never turns to General's of its name: not one
// that 0.9 wrote, which has no id, nor one of an agent whose id is its name.
func TestAStateNeverTakesUpGeneralsAgentOfItsName(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.withProjects(t)
		ctx := context.Background()
		made, err := b.api.PutAgent(ctx, tex.AgentSpec{Agent: "captain", Model: "claude-opus-5-5", Instructions: "General's"})
		if err != nil {
			t.Fatal(err)
		}
		r := &agentResource{client: b.api}
		for _, id := range []types.String{types.StringNull(), types.StringValue("captain")} {
			m := canonicalModel(made)
			m.ID, m.Project = id, types.StringValue("Security")
			state := held(t, r, m)
			read := fwresource.ReadResponse{State: state}
			r.Read(ctx, fwresource.ReadRequest{State: state}, &read)
			if read.Diagnostics.HasError() || !read.State.Raw.IsNull() {
				t.Errorf("id %s: a refresh kept an agent: %v %v", id, read.Diagnostics, read.State.Raw)
			}
			changed := fwresource.UpdateResponse{State: state}
			r.Update(ctx, fwresource.UpdateRequest{State: state, Plan: tfsdk.Plan{Schema: state.Schema, Raw: state.Raw}}, &changed)
			if !changed.Diagnostics.HasError() {
				t.Errorf("id %s: an update was taken", id)
			}
			gone := fwresource.DeleteResponse{State: state}
			r.Delete(ctx, fwresource.DeleteRequest{State: state}, &gone)
			if gone.Diagnostics.HasError() {
				t.Errorf("id %s: %v", id, gone.Diagnostics)
			}
			if err := b.captains(map[string]string{"general.captain": "General's"})(nil); err != nil {
				t.Errorf("id %s: after a destroy, %v", id, err)
			}
		}
		// One of General's own, from 0.9, is found and gets its id.
		m := canonicalModel(made)
		state := held(t, r, m)
		read := fwresource.ReadResponse{State: state}
		r.Read(ctx, fwresource.ReadRequest{State: state}, &read)
		var now agentModel
		if diags := read.State.Get(ctx, &now); diags.HasError() || now.ID.ValueString() != "general.captain" {
			t.Errorf("General's own has id %s: %v %v", now.ID, diags, read.Diagnostics)
		}
	})
}

// A Tex from before agents were named inside their project gives each its name
// alone, which is one agent's in the org.
func TestAnAgentOnATexOfNamesAloneIsItsName(t *testing.T) {
	t.Parallel()
	b := newBackend(startFake(t, "key"), "key", false)
	b.withProjects(t)
	v, _ := fakes.Load(b.url)
	v.(*fakeGlen).namesAlone = true
	its := b.config(captainIn("security", "Security", "Security's"))
	b.test(t, resource.TestCase{Steps: []resource.TestStep{
		{Config: its, Check: b.captains(map[string]string{"captain": "Security's"})},
		{Config: its, ConfigPlanChecks: noChange()},
		{
			Config:      b.config(captainIn("security", "Security", "Security's") + captainIn("general", "", "General's")),
			ExpectError: regexp.MustCompile("Agent already exists"),
		},
		{Config: its, Check: b.captains(map[string]string{"captain": "Security's"})},
	}})
}

// General's agents from before Tex named new ones inside their project keep
// their name as their id, beside another project's of that name.
func TestAnAgentFromBeforeKeepsItsIDBesideAnotherOfItsName(t *testing.T) {
	t.Parallel()
	b := newBackend(startFake(t, "key"), "key", false)
	its := b.withProjects(t) + ".captain"
	v, _ := fakes.Load(b.url)
	fake := v.(*fakeGlen)
	fake.namesAlone = true
	generals := captainIn("general", "", "General's")
	both := b.config(generals + captainIn("security", "Security", "Security's"))
	b.test(t, resource.TestCase{Steps: []resource.TestStep{
		{Config: b.config(generals), Check: b.captains(map[string]string{"captain": "General's"})},
		{
			PreConfig: func() { fake.namesAlone = false },
			Config:    both,
			Check:     b.captains(map[string]string{"captain": "General's", its: "Security's"}),
		},
		{Config: both, ConfigPlanChecks: noChange()},
		{Config: b.config(captainIn("security", "Security", "Security's")), Check: b.captains(map[string]string{its: "Security's"})},
		// General's is gone, and its name alone reaches no other project's.
		{Config: b.config(captainIn("security", "Security", "Security's")), ConfigPlanChecks: noChange()},
	}})
}

// beside is an org on the fake where project Security's captain has its name as
// its id, as 0.9 made it, and General's has an id that says General.
func beside(t *testing.T) (backend, *fakeGlen) {
	b := newBackend(startFake(t, "key"), "key", false)
	b.withProjects(t)
	for _, in := range []string{"Security", ""} {
		if _, err := b.api.PutAgentAt(context.Background(), map[string]string{"": "general.captain", "Security": "captain"}[in],
			tex.AgentSpec{Agent: "captain", Model: "claude-opus-5-5", Instructions: in, Project: in}); err != nil {
			t.Fatal(err)
		}
	}
	v, _ := fakes.Load(b.url)
	return b, v.(*fakeGlen)
}

// A state that 0.9 wrote, with no id, finds its own agent, though its project
// has a new name since or its name still holds the project. It is never dropped
// without a word.
func TestAStateFromBeforeFindsItsOwnAgent(t *testing.T) {
	t.Parallel()
	b, fake := beside(t)
	ctx := context.Background()
	for _, c := range []struct{ name, project, want string }{
		{"captain", "Security", "captain"},
		{"captain", "", "general.captain"},
		{"Security/captain", "", "captain"},
		{"proj_0123.captain", "", "captain"},
		{"captain", "Its old name", "captain"},
	} {
		got, err := stateID(ctx, b.api, types.StringNull(), types.StringValue(c.project), types.StringValue(c.name))
		if err != nil || got != c.want {
			t.Errorf("%q in %q is %q, want %q: %v", c.name, c.project, got, c.want, err)
		}
	}
	fake.mu.Lock()
	delete(fake.agents, "captain")
	fake.mu.Unlock()
	a, err := b.api.GetAgent(ctx, "general.captain")
	if err != nil {
		t.Fatal(err)
	}
	r := &agentResource{client: b.api}
	m := canonicalModel(a)
	m.Project = types.StringValue("Its old name")
	state := held(t, r, m)
	read := fwresource.ReadResponse{State: state}
	r.Read(ctx, fwresource.ReadRequest{State: state}, &read)
	if !read.Diagnostics.HasError() || read.State.Raw.IsNull() {
		t.Errorf("a project that is not there dropped the agent: %v", read.Diagnostics)
	}
}

// A policy stays with its agent: it reaches General's agent of that name neither
// when its own is named as project/name nor once its own is gone.
func TestAPolicyStaysWithItsOwnAgent(t *testing.T) {
	t.Parallel()
	b, _ := beside(t)
	ctx := context.Background()
	policies := func() string {
		all, err := b.api.ToolPolicies(ctx)
		if err != nil {
			t.Fatal(err)
		}
		said := []string{}
		for _, p := range all {
			said = append(said, deref(p.Agent)+" "+p.Policy)
		}
		return strings.Join(said, ", ")
	}
	never := "never"
	if err := b.api.PutToolPolicy(ctx, "tex", "add_tasks", str("general.captain"), &never); err != nil {
		t.Fatal(err)
	}
	its := b.config(`
resource "tex_tool_policy" "its" {
  tool     = "tex"
  function = "add_tasks"
  agent    = "Security/captain"
  policy   = "approve"
}
`)
	b.test(t, resource.TestCase{Steps: []resource.TestStep{
		{Config: its, Check: func(*terraform.State) error {
			if got := policies(); got != "captain approve, general.captain never" {
				return fmt.Errorf("got %s", got)
			}
			return nil
		}},
		{Config: its, ConfigPlanChecks: noChange()},
		{
			PreConfig: func() {
				if err := b.api.DeleteAgent(ctx, "captain"); err != nil {
					t.Fatal(err)
				}
			},
			Config: b.config(""),
		},
	}})
	if got := policies(); got != "general.captain never" {
		t.Errorf("General's is %q", got)
	}
}

func TestANameAloneImportsGeneralsAgent(t *testing.T) {
	t.Parallel()
	b, _ := beside(t)
	for said, want := range map[string]string{"captain": "general.captain", "Security/captain": "captain", "general/captain": "general.captain"} {
		if got, err := meantID(context.Background(), b.api, said); err != nil || got != want {
			t.Errorf("%s is %q, want %q: %v", said, got, want, err)
		}
	}
}

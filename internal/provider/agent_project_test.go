package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

// withProjects gives b's org the projects General, called Home, and
// Security, whose id it answers.
func (b backend) withProjects(t *testing.T) string {
	if !b.real {
		v, _ := fakes.Load(b.url)
		v.(*fakeGlen).projects = map[string]string{tex.General: "Home", "proj_0123": "Security"}
		return "proj_0123"
	}
	b.send(t, http.MethodPut, "/v1/projects/general", `{"name": "Home"}`)
	return b.send(t, http.MethodPost, "/v1/projects", `{"name": "Security"}`).ID
}

// send is a call of the real Tex's API that the provider does not make.
func (b backend) send(t *testing.T, method, path, body string) (out tex.Project) {
	req, err := http.NewRequest(method, b.url+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+b.key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	said, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode >= 300 {
		t.Fatalf("%s %s: %d %s %v", method, path, resp.StatusCode, said, err)
	}
	_ = json.Unmarshal(said, &out)
	return out
}

func triageIn(project, instructions string) string {
	if project != "" {
		project = fmt.Sprintf("project = %q", project)
	}
	return fmt.Sprintf(`
resource "tex_agent" "triage" {
  name         = "alert-triage"
  instructions = %q
  model        = "claude-opus-5-5"
  %s
}
`, instructions, project)
}

// agentIn checks where the agent is, and its version unless that is 0.
func (b backend) agentIn(project string, version int64) resource.TestCheckFunc {
	return func(*terraform.State) error {
		id, err := agentID(context.Background(), b.api, project, "alert-triage")
		if err != nil {
			return err
		}
		got, err := b.api.GetAgent(context.Background(), id)
		if err != nil {
			return err
		}
		if got.Spec.Project != project || version != 0 && got.Version != version {
			return fmt.Errorf("Tex has version %d in project %q, want %d in %q", got.Version, got.Spec.Project, version, project)
		}
		return nil
	}
}

func projectIs(v knownvalue.Check) []statecheck.StateCheck {
	return []statecheck.StateCheck{statecheck.ExpectKnownValue(triageAddr, tfjsonpath.New("project"), v)}
}

func noChange() resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}
}

func updates() resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(triageAddr, plancheck.ResourceActionUpdate)}}
}

// remake deletes the agent of project was and makes another of its name in
// project, as someone may past Terraform: an agent stays in its project.
func (b backend) remake(t *testing.T, was, project string) func() {
	return func() {
		ctx := context.Background()
		id, err := agentID(ctx, b.api, was, "alert-triage")
		if err != nil {
			t.Fatal(err)
		}
		a, err := b.api.GetAgent(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := b.api.DeleteAgent(ctx, id); err != nil {
			t.Fatal(err)
		}
		a.Spec.Project = project
		if id, err = agentID(ctx, b.api, project, "alert-triage"); err != nil {
			t.Fatal(err)
		}
		if _, err := b.api.PutAgentAt(ctx, id, a.Spec); err != nil {
			t.Fatal(err)
		}
	}
}

var stays = regexp.MustCompile(`an\s+agent\s+stays\s+in\s+the\s+project\s+it\s+was\s+made\s+in`)

// Files that name no project plan no change wherever the agent is, and
// apply leaving it there.
func TestAnAgentWithNoProjectStaysWhereItIs(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.withProjects(t)
		b.test(t, resource.TestCase{Steps: []resource.TestStep{
			{Config: b.config(triageIn("", "one")), Check: b.agentIn("", 1), ConfigStateChecks: projectIs(knownvalue.Null())},
			{Config: b.config(triageIn("", "one")), ConfigPlanChecks: noChange()},
		}})
	})
	eachBackend(t, func(t *testing.T, b backend) {
		b.withProjects(t)
		b.test(t, resource.TestCase{Steps: []resource.TestStep{
			{Config: b.config(triageIn("Security", "one")), Check: b.agentIn("Security", 1)},
			{Config: b.config(triageIn("", "one")), ConfigPlanChecks: noChange(), ConfigStateChecks: projectIs(knownvalue.StringExact("Security"))},
			{Config: b.config(triageIn("", "two")), ConfigPlanChecks: updates(), Check: b.agentIn("Security", 0)},
		}})
	})
}

// A project is written by name in any case, or by id, and each reads back as
// written. A plan that names another is refused, and replaces nothing.
func TestAnAgentsProjectReadsBackAsWrittenAndNeverChanges(t *testing.T) {
	t.Parallel()
	for _, in := range []string{"", "Security"} {
		eachBackend(t, func(t *testing.T, b backend) {
			id := b.withProjects(t)
			spellings, other := []string{"general", "home"}, "Security"
			if in != "" {
				spellings, other = []string{"Security", "security", id}, "general"
			}
			var steps []resource.TestStep
			for _, written := range spellings {
				config := b.config(triageIn(written, "one"))
				as := projectIs(knownvalue.StringExact(written))
				steps = append(steps,
					resource.TestStep{Config: config, Check: b.agentIn(in, 1), ConfigStateChecks: as},
					resource.TestStep{Config: config, ConfigPlanChecks: noChange()},
					resource.TestStep{Config: b.config(triageIn(other, "one")), PlanOnly: true, ExpectError: stays},
				)
			}
			// One of its name made elsewhere is another agent, and its own is gone.
			steps = append(steps, resource.TestStep{
				PreConfig: b.remake(t, in, other),
				Config:    b.config(triageIn(spellings[0], "one")),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(triageAddr, plancheck.ResourceActionCreate),
				}},
				Check: resource.ComposeTestCheckFunc(b.agentIn(in, 0), b.agentIn(strings.Replace(other, "general", "", 1), 0)),
			})
			b.test(t, resource.TestCase{Steps: steps})
		})
	}
}

// A Tex run with its captains off finds no project, and a file that names
// one still plans no change.
func TestAnAgentsProjectOutlivesTheCaptains(t *testing.T) {
	t.Parallel()
	key := randomKey(t)
	b := newBackend(startFake(t, key), key, false)
	config := b.config(triageIn(b.withProjects(t), "one"))
	off := func() {
		v, _ := fakes.Load(b.url)
		v.(*fakeGlen).captainsOff = true
	}
	b.test(t, resource.TestCase{Steps: []resource.TestStep{
		{Config: config},
		{PreConfig: off, Config: config, ConfigPlanChecks: noChange()},
	}})
}

func TestAnEmptyProjectIsRefused(t *testing.T) {
	t.Parallel()
	b := newBackend(startFake(t, "key"), "key", false)
	config := strings.Replace(triageIn("x", "one"), `"x"`, `""`, 1)
	b.test(t, resource.TestCase{Steps: []resource.TestStep{{
		Config: b.config(config), PlanOnly: true, ExpectError: regexp.MustCompile("Leave it out"),
	}}})
}

func TestAProjectTexHasNotIsRefusedAtPlan(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.withProjects(t)
		b.test(t, resource.TestCase{Steps: []resource.TestStep{{
			Config:      b.config(triageIn("Secruity", "one")),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`the org has no project "Secruity"`),
		}}})
	})
}

func TestAnAgentIsImportedInItsProject(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.withProjects(t)
		b.test(t, resource.TestCase{Steps: []resource.TestStep{
			{Config: b.config(triageIn("Security", "one")), Check: b.agentIn("Security", 1)},
			{ResourceName: triageAddr, ImportState: true, ImportStateId: "Security/alert-triage", ImportStateVerifyIdentifierAttribute: "name", ImportStateVerify: true},
		}})
	})
}

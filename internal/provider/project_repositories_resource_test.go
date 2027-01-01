package provider

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

const atRepositories = "tex_project_repositories.security"

func (b backend) uses(project string, want ...tex.Repository) resource.TestCheckFunc {
	return func(*terraform.State) error {
		got, err := b.api.GetProjectRepositories(context.Background(), project)
		if err != nil {
			return err
		}
		if !slices.Equal(got.Repositories, want) {
			return fmt.Errorf("Tex has %v, want %v", got.Repositories, want)
		}
		return nil
	}
}

func repositories(body string) string {
	return fmt.Sprintf("resource \"tex_project_repositories\" \"security\" {\n  %s\n}\n", body)
}

func TestAProjectsRepositoriesAreSetImportedAndTakenOnDestroy(t *testing.T) {
	t.Parallel()
	key := randomKey(t)
	b := newBackend(startFake(t, key), key, false)
	id := b.withProjects(t)
	v, _ := fakes.Load(b.url)
	fake := v.(*fakeGlen)
	fake.orgRepositories = map[string]string{"acme/api": tex.Writes, "acme/docs": tex.Reads}
	both := repositories(`project = "security"
  read    = ["acme/docs"]
  write   = ["Acme/API"]`)
	docs := tex.Repository{Name: "acme/docs", Level: tex.Reads}
	api := tex.Repository{Name: "acme/api", Level: tex.Writes}
	refuses := func(body, why string) resource.TestStep {
		return resource.TestStep{Config: b.config(repositories(body)), ExpectError: regexp.MustCompile(why)}
	}
	b.test(t, resource.TestCase{
		CheckDestroy: b.uses(id),
		Steps: []resource.TestStep{
			refuses(`project = "nowhere"`, "no project \"nowhere\""),
			refuses("project = \"Security\"\n  read = [\"api\"]", "owner/name"),
			refuses("project = \"Security\"\n  read = [\"acme/api\"]\n  write = [\"Acme/Api\"]", "named twice"),
			refuses("project = \"Security\"\n  write = [\"acme/docs\"]", "only reads acme/docs"),
			refuses("project = \"Security\"\n  read = [\"acme/payroll\"]", "does not have\\s+acme/payroll"),
			{
				Config: b.config(both),
				Check: resource.ComposeTestCheckFunc(
					b.uses(id, docs, api),
					resource.TestCheckResourceAttr(atRepositories, "project_id", id),
				),
			},
			{Config: b.config(both), ConfigPlanChecks: noChange()},
			{
				ResourceName:                         atRepositories,
				ImportState:                          true,
				ImportStateId:                        id,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "project_id",
				// As Tex writes them, and by the id it was imported by.
				ImportStateVerifyIgnore: []string{"project", "write"},
			},
			{
				// The console took one; the next apply gives it again.
				PreConfig: func() {
					if _, err := b.api.PutProjectRepositories(context.Background(), id, []tex.Repository{docs}); err != nil {
						t.Fatal(err)
					}
				},
				Config: b.config(both),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(atRepositories, plancheck.ResourceActionUpdate)},
				},
				Check: b.uses(id, docs, api),
			},
			{
				// The same project by its id, which takes nothing from it.
				Config: b.config(strings.Replace(both, "security\"\n", id+"\"\n", 1)),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(atRepositories, plancheck.ResourceActionUpdate)},
				},
				Check: b.uses(id, docs, api),
			},
			{
				PreConfig: func() { fake.projects["proj_ops"] = "Ops" },
				Config:    b.config(strings.Replace(both, "security\"\n", "Ops\"\n", 1)),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(atRepositories, plancheck.ResourceActionReplace)},
				},
				Check: resource.ComposeTestCheckFunc(b.uses(id), b.uses("proj_ops", docs, api)),
			},
			{
				// Archived, it is gone, and the plan says there is no such project.
				PreConfig:   func() { fake.archived["proj_ops"] = true },
				Config:      b.config(strings.Replace(both, "security\"\n", "Ops\"\n", 1)),
				ExpectError: regexp.MustCompile("no project \"Ops\""),
			},
		},
	})
}

func TestAProjectThatHasRepositoriesIsImported(t *testing.T) {
	t.Parallel()
	key := randomKey(t)
	b := newBackend(startFake(t, key), key, false)
	id := b.withProjects(t)
	v, _ := fakes.Load(b.url)
	docs := tex.Repository{Name: "acme/docs", Level: tex.Reads}
	v.(*fakeGlen).repositories[id] = []tex.Repository{docs}
	b.test(t, resource.TestCase{
		CheckDestroy: b.uses(id, docs),
		Steps: []resource.TestStep{{
			Config:      b.config(repositories(`project = "Security"`)),
			ExpectError: regexp.MustCompile("has repositories already"),
		}},
	})
}

// An org whose admins have ticked none has none to give.
func TestRepositoriesWaitForAnAdminsTicks(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		id := b.withProjects(t)
		b.test(t, resource.TestCase{
			CheckDestroy: b.uses(id),
			Steps: []resource.TestStep{{
				Config:      b.config(repositories("project = \"Security\"\n  read = [\"acme/docs\"]")),
				ExpectError: regexp.MustCompile("picked no GitHub"),
			}},
		})
	})
}

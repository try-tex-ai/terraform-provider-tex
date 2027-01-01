package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// readerConfig is an agent on the handbook, with more in its block, and the
// two others it may read.
func readerConfig(instructions, more string) string {
	config := ""
	for _, name := range []string{"handbook", "legal", "security"} {
		config += fmt.Sprintf(`
resource "tex_knowledge_base" %[1]q {
  name        = %[1]q
  description = "What we know."

  curator {
    model          = "claude-opus-5-5"
    tokens_per_day = 1000
  }
}

resource "tex_project_knowledge_base" %[1]q {
  project        = "general"
  knowledge_base = tex_knowledge_base.%[1]s.name
}
`, name)
	}
	return config + fmt.Sprintf(`
resource "tex_agent" "reader" {
  name           = "reader"
  instructions   = %q
  model          = "claude-opus-5-5"
  knowledge_base = tex_project_knowledge_base.handbook.knowledge_base
  %s
  depends_on     = [tex_project_knowledge_base.legal, tex_project_knowledge_base.security]
}
`, instructions, more)
}

func (b backend) readerReads(want ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		a, err := b.api.GetAgent(context.Background(), "reader")
		if err != nil {
			return err
		}
		got := []string{}
		if a.Spec.AlsoReads != nil {
			got = slices.Sorted(slices.Values(*a.Spec.AlsoReads))
		}
		if !slices.Equal(got, want) {
			return fmt.Errorf("reader also reads %v, want %v", got, want)
		}
		return nil
	}
}

func TestAgentAlsoReads(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.withAccess()
		const both = `also_reads = [tex_knowledge_base.security.name, "legal"]`
		same := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}
		elsewhere := func(names ...string) func() {
			return func() {
				a, err := b.api.GetAgent(context.Background(), "reader")
				if err != nil {
					t.Fatal(err)
				}
				a.Spec.AlsoReads = &names
				if _, err := b.api.PutAgent(context.Background(), a.Spec); err != nil {
					t.Fatal(err)
				}
			}
		}
		b.test(t, resource.TestCase{Steps: []resource.TestStep{
			{Config: b.config(readerConfig("Read.", "")), Check: b.readerReads()},
			{Config: b.config(readerConfig("Read.", both)), Check: b.readerReads("legal", "security")},
			{
				ResourceName: "tex_agent.reader", ImportState: true, ImportStateId: "reader",
				ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "name",
			},
			// A list it says is put back.
			{
				PreConfig: elsewhere("legal"),
				Config:    b.config(readerConfig("Read.", both)), Check: b.readerReads("legal", "security"),
			},
			{Config: b.config(readerConfig("Read.", "also_reads = []")), Check: b.readerReads()},
			// One it does not say is the console's: no difference, and kept by an
			// apply of something else.
			{PreConfig: elsewhere("legal"), Config: b.config(readerConfig("Read.", "")), ConfigPlanChecks: same},
			{Config: b.config(readerConfig("Read more.", "")), Check: b.readerReads("legal")},
			// Without a main one it reads no others.
			{
				Config: b.config(strings.Replace(readerConfig("Read more.", ""), "tex_project_knowledge_base.handbook.knowledge_base", "null", 1)),
				Check:  b.readerReads(),
			},
		}})
	})
}

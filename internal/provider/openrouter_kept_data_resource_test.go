package provider

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func (b backend) glenAllowsKeptData(want bool) resource.TestCheckFunc {
	return func(*terraform.State) error {
		keys, err := b.api.ModelKeys(context.Background())
		if err != nil {
			return err
		}
		if got := keys["openrouter"].KeptData.Allowed; got != want {
			return fmt.Errorf("glen says kept data allowed is %t, want %t", got, want)
		}
		return nil
	}
}

func TestKeptDataIsAllowedImportedAndTakenBackOnDestroy(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		allowed := func(v bool) string {
			return b.config(fmt.Sprintf(`
resource "tex_openrouter_kept_data" "org" {
  allowed = %t
}
`, v))
		}
		const at = "tex_openrouter_kept_data.org"
		b.test(t, resource.TestCase{
			CheckDestroy: b.glenAllowsKeptData(false),
			Steps: []resource.TestStep{
				{
					Config: allowed(false),
					Check: resource.ComposeTestCheckFunc(
						b.glenAllowsKeptData(false),
						resource.TestCheckNoResourceAttr(at, "allowed_by"),
					),
				},
				{
					Config: allowed(true),
					Check: resource.ComposeTestCheckFunc(
						b.glenAllowsKeptData(true),
						resource.TestCheckResourceAttrSet(at, "allowed_by"),
						resource.TestCheckResourceAttrSet(at, "allowed_at"),
					),
				},
				{
					ResourceName:                         at,
					ImportState:                          true,
					ImportStateId:                        "org",
					ImportStateVerify:                    true,
					ImportStateVerifyIdentifierAttribute: "allowed_at",
				},
				{
					// The console took it back; the next apply allows it again.
					PreConfig: func() {
						if err := b.api.PutKeptData(context.Background(), false); err != nil {
							t.Fatal(err)
						}
					},
					Config: allowed(true),
					ConfigPlanChecks: resource.ConfigPlanChecks{
						PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(at, plancheck.ResourceActionUpdate)},
					},
					Check: b.glenAllowsKeptData(true),
				},
			},
		})
	})
}

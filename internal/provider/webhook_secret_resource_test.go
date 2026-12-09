package provider

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func (b backend) glenHasWebhookSecret(source string, want bool) resource.TestCheckFunc {
	return func(*terraform.State) error {
		w, err := b.api.Webhook(context.Background(), source)
		if err != nil {
			return err
		}
		if w.Secret.Set != want {
			return fmt.Errorf("the %s webhook secret is set: %v, want %v", source, w.Secret.Set, want)
		}
		return nil
	}
}

func webhookConfig(typeName, secret string, version int) string {
	return fmt.Sprintf(`
resource "tex_%s" "org" {
  secret_wo         = %q
  secret_wo_version = %d
}
`, typeName, secret, version)
}

func TestEachWebhookSecretIsSetRotatedAndRemovedOnDestroy(t *testing.T) {
	t.Parallel()
	for _, s := range []struct {
		source        webhookSource
		first, second string
	}{
		{githubWebhook, "first-webhook-secret-0001", "second-webhook-secret-002"},
		{stripeWebhook, "whsec_first-webhook-secret-01", "whsec_second-webhook-secret-2"},
		{signedWebhook, "first-webhook-secret-0001", "second-webhook-secret-002"},
	} {
		name := s.source.name
		address := "tex_" + s.source.typeName + ".org"
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			eachBackend(t, func(t *testing.T, b backend) {
				b.test(t, resource.TestCase{
					CheckDestroy: b.glenHasWebhookSecret(name, false),
					Steps: []resource.TestStep{
						{
							Config: b.config(webhookConfig(s.source.typeName, s.first, 1)),
							Check: resource.ComposeTestCheckFunc(
								b.glenHasWebhookSecret(name, true),
								resource.TestCheckResourceAttr(address, "id", name),
								resource.TestMatchResourceAttr(address, "path", saying("/webhooks/"+name+"/")),
								resource.TestCheckResourceAttrSet(address, "set_by"),
								resource.TestCheckNoResourceAttr(address, "secret_wo"),
							),
						},
						{
							Config: b.config(webhookConfig(s.source.typeName, s.second, 2)),
							Check:  b.glenHasWebhookSecret(name, true),
						},
						{
							// Removed in the console, the next apply sets it again.
							PreConfig: func() {
								if err := b.api.DeleteWebhookSecret(context.Background(), name); err != nil {
									t.Fatal(err)
								}
							},
							Config: b.config(webhookConfig(s.source.typeName, s.second, 2)),
							Check:  b.glenHasWebhookSecret(name, true),
						},
					},
				})
			})
		})
	}
}

func TestEachWebhookSecretIsItsOwn(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.test(t, resource.TestCase{
			Steps: []resource.TestStep{{
				Config: b.config(webhookConfig(signedWebhook.typeName, "only-the-signed-one-01", 1)),
				Check: resource.ComposeTestCheckFunc(
					b.glenHasWebhookSecret("hook", true),
					b.glenHasWebhookSecret("github", false),
					b.glenHasWebhookSecret("stripe", false),
				),
			}},
		})
	})
}

func TestWebhookSecretGlenRefusesShowsItsMessage(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.test(t, resource.TestCase{
			Steps: []resource.TestStep{{
				Config:      b.config(webhookConfig(githubWebhook.typeName, "short", 1)),
				ExpectError: saying("a webhook secret is 16 to 256 printable characters with no spaces"),
			}},
		})
	})
}

func TestStripeWebhookSecretMustBeStripes(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.test(t, resource.TestCase{
			Steps: []resource.TestStep{{
				Config:      b.config(webhookConfig(stripeWebhook.typeName, "not-a-stripe-secret-0001", 1)),
				ExpectError: saying("starts with whsec_"),
			}},
		})
	})
}

func TestAWebhookSecretSetElsewhereIsKeptWithoutTheSecret(t *testing.T) {
	t.Parallel()
	const kept = `
resource "tex_signed_webhook_secret" "org" {}
`
	eachBackend(t, func(t *testing.T, b backend) {
		b.test(t, resource.TestCase{
			CheckDestroy: b.glenHasWebhookSecret("hook", false),
			Steps: []resource.TestStep{
				{
					Config:      b.config(kept),
					ExpectError: saying("Tex holds none for the org"),
				},
				{
					PreConfig: func() {
						if err := b.api.PutWebhookSecret(context.Background(), "hook", "set-in-the-console-0001"); err != nil {
							t.Fatal(err)
						}
					},
					Config: b.config(kept),
					Check: resource.ComposeTestCheckFunc(
						b.glenHasWebhookSecret("hook", true),
						resource.TestCheckResourceAttrSet("tex_signed_webhook_secret.org", "set_by"),
					),
				},
				{
					Config:           b.config(kept),
					ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				},
			},
		})
	})
}

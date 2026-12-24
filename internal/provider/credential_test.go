package provider

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

// nothingHolds checks that no attribute of any resource in state holds
// any of values: a write-only value never reaches state.
func nothingHolds(values ...string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		for addr, r := range s.RootModule().Resources {
			for k, v := range r.Primary.Attributes {
				for _, value := range values {
					if strings.Contains(v, value) {
						return fmt.Errorf("%s.%s holds a write-only value", addr, k)
					}
				}
			}
		}
		return nil
	}
}

// credentialIs checks Tex shows tool's credential set, ending in last4.
func (b backend) credentialIs(tool, last4 string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		got, err := b.api.GetToolCredential(context.Background(), tool)
		if err != nil {
			return err
		}
		if !got.Set || got.Last4 == nil || *got.Last4 != last4 {
			return fmt.Errorf("glen shows %s's credential %+v, want set ending %s", tool, got, last4)
		}
		return nil
	}
}

// secretsOf is what the backend's vault holds whose name ends with
// suffix: the fake's own values, or the real Tex's fake Secrets Manager.
func (b backend) secretsOf(suffix string) map[string]string {
	if !b.real {
		v, _ := fakes.Load(b.url)
		f := v.(*fakeGlen)
		f.mu.Lock()
		defer f.mu.Unlock()
		out := map[string]string{}
		for name, value := range f.credentials {
			if strings.HasSuffix("tool/"+name+"/credential", suffix) {
				out[name] = value
			}
		}
		for p, value := range f.modelKeys {
			if strings.HasSuffix("model-key/"+p, suffix) {
				out[p] = value
			}
		}
		return out
	}
	v, _ := vaults.Load(b.url)
	return v.(*fakeVault).holding(suffix)
}

func datadogConfig(value string, version int) string {
	return fmt.Sprintf(`
resource "tex_tool" "datadog" {
  name = "datadog"
  url  = "https://mcp.datadoghq.com/mcp"
  credential {
    kind   = "api-key"
    header = "DD-API-KEY"
  }
  credential_wo         = %q
  credential_wo_version = %d
}
`, value, version)
}

func TestToolCredentialIsWrittenToGlenAndNeverToState(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		const first, second = "dd-first-secret-0001", "dd-second-secret-0002"
		datadog := tex.ToolSpec{Name: "datadog", URL: str("https://mcp.datadoghq.com/mcp"), Credential: &tex.ToolCredential{Kind: "api-key", Header: str("DD-API-KEY")}}
		b.test(t, resource.TestCase{
			CheckDestroy: resource.ComposeTestCheckFunc(b.toolsGone("datadog"), func(*terraform.State) error {
				if held := b.secretsOf("tool/datadog/credential"); len(held) > 0 {
					return fmt.Errorf("the vault still holds the tool's credential: %v", len(held))
				}
				return nil
			}),
			Steps: []resource.TestStep{
				{
					Config: b.config(datadogConfig(first, 1)),
					Check:  resource.ComposeTestCheckFunc(b.glenHasTool(datadog, 1), b.credentialIs("datadog", "0001"), nothingHolds(first), resource.TestCheckNoResourceAttr("tex_tool.datadog", "credential_wo")),
				},
				{
					// A new value at the same version is not compared, so not written.
					Config:           b.config(datadogConfig(second, 1)),
					ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
					Check:            b.credentialIs("datadog", "0001"),
				},
				{
					Config: b.config(datadogConfig(second, 2)),
					ConfigPlanChecks: resource.ConfigPlanChecks{
						PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("tex_tool.datadog", plancheck.ResourceActionUpdate)},
					},
					Check: resource.ComposeTestCheckFunc(b.glenHasTool(datadog, 1), b.credentialIs("datadog", "0002"), nothingHolds(first, second)),
				},
				{
					// Without the block, the record names no credential, and Tex drops the value.
					Config: b.config(`
resource "tex_tool" "datadog" {
  name = "datadog"
  url  = "https://mcp.datadoghq.com/mcp"
}
`),
					Check: resource.ComposeTestCheckFunc(b.glenHasTool(tex.ToolSpec{Name: "datadog", URL: str("https://mcp.datadoghq.com/mcp")}, 2), func(*terraform.State) error {
						if held := b.secretsOf("tool/datadog/credential"); len(held) > 0 {
							return fmt.Errorf("the vault still holds a credential the record does not name")
						}
						return nil
					}),
				},
			},
		})
	})
}

func datadogAt(url, value string, version int) string {
	return strings.Replace(datadogConfig(value, version), "https://mcp.datadoghq.com/mcp", url, 1)
}

func TestToolCredentialMovesOnlyWithANewValue(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		const first, second = "dd-first-secret-0001", "dd-second-secret-0002"
		const there = "https://mcp.datadoghq.eu/mcp"
		b.test(t, resource.TestCase{
			CheckDestroy: b.toolsGone("datadog"),
			Steps: []resource.TestStep{
				{Config: b.config(datadogAt("https://mcp.datadoghq.com/mcp", first, 1)), Check: b.credentialIs("datadog", "0001")},
				{
					// Tex sends a value only where it was set for.
					Config:      b.config(datadogAt(there, first, 1)),
					ExpectError: saying("remove the credential, change the tool, then set the credential again"),
				},
				{
					// With a new value, the provider removes the old one, moves the tool and sets it.
					Config: b.config(datadogAt(there, second, 2)),
					Check: resource.ComposeTestCheckFunc(
						b.glenHasTool(tex.ToolSpec{Name: "datadog", URL: str(there), Credential: &tex.ToolCredential{Kind: "api-key", Header: str("DD-API-KEY")}}, 2),
						b.credentialIs("datadog", "0002"), nothingHolds(first, second)),
				},
			},
		})
	})
}

func TestToolCredentialIsRefusedWhereGlenWouldRefuseIt(t *testing.T) {
	t.Parallel()
	b := newBackend(startFake(t, "k"), "k", false)
	for _, c := range []struct{ config, msg string }{
		{`credential_wo = "dd-secret-0001"`, "add a credential block naming its kind"},
		{"credential {\n  kind = \"oauth\"\n}", `credential.kind "oauth" is not one Tex has`},
		{"credential {\n  kind      = \"api-key\"\n  client_id = \"glen\"\n}", "client_id is a service credential's"},
		{"credential {\n  kind   = \"service\"\n  header = \"DD-API-KEY\"\n}", "leave header out"},
		{"credential {\n  kind = \"service\"\n}", "A service credential needs token_url"},
		{"credential {\n  kind = \"github-app\"\n}", "A github-app credential needs token_url"},
		{"credential {\n  kind   = \"github-app\"\n  header = \"X\"\n}", "leave header out"},
	} {
		b.test(t, resource.TestCase{Steps: []resource.TestStep{{
			Config:      b.config(fmt.Sprintf("resource \"tex_tool\" \"x\" {\n  name = \"x\"\n  url  = \"https://x.example/mcp\"\n  %s\n}\n", c.config)),
			PlanOnly:    true,
			ExpectError: saying(c.msg),
		}}})
	}
}

func modelKeyConfig(key string, version int) string {
	return fmt.Sprintf(`
resource "tex_model_key" "anthropic" {
  model_provider = "anthropic"
  key_wo         = %q
  key_wo_version = %d
}
`, key, version)
}

func TestModelKeyIsWrittenToGlenRotatedByVersionAndRemovedOnDestroy(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		const first, second = "sk-ant-tf-first-0001", "sk-ant-tf-second-0002"
		keySet := func(last4 string) resource.TestCheckFunc {
			return func(*terraform.State) error {
				keys, err := b.api.ModelKeys(context.Background())
				if err != nil {
					return err
				}
				if k := keys["anthropic"]; !k.Set || k.Last4 == nil || *k.Last4 != last4 {
					return fmt.Errorf("glen shows the anthropic key %+v, want set ending %s", k, last4)
				}
				return nil
			}
		}
		b.test(t, resource.TestCase{
			CheckDestroy: func(*terraform.State) error {
				keys, err := b.api.ModelKeys(context.Background())
				if err != nil {
					return err
				}
				if keys["anthropic"].Set {
					return fmt.Errorf("the anthropic key is still set")
				}
				return nil
			},
			Steps: []resource.TestStep{
				{
					Config: b.config(modelKeyConfig(first, 1)),
					Check: resource.ComposeTestCheckFunc(keySet("0001"), nothingHolds(first),
						resource.TestCheckResourceAttr("tex_model_key.anthropic", "last4", "0001"), resource.TestCheckNoResourceAttr("tex_model_key.anthropic", "key_wo")),
				},
				{
					Config:           b.config(modelKeyConfig(second, 1)),
					ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				},
				{
					Config: b.config(modelKeyConfig(second, 2)),
					Check:  resource.ComposeTestCheckFunc(keySet("0002"), nothingHolds(first, second), resource.TestCheckResourceAttr("tex_model_key.anthropic", "last4", "0002")),
				},
			},
		})
	})
}

func TestAnOpenRouterKeyIsSetAndRemoved(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.test(t, resource.TestCase{
			CheckDestroy: func(*terraform.State) error {
				keys, err := b.api.ModelKeys(context.Background())
				if err != nil {
					return err
				}
				if keys["openrouter"].Set {
					return fmt.Errorf("the openrouter key is still set")
				}
				return nil
			},
			Steps: []resource.TestStep{{
				Config: b.config("resource \"tex_model_key\" \"openrouter\" {\n  model_provider = \"openrouter\"\n  key_wo = \"sk-or-tf-only-0003\"\n}\n"),
				Check: resource.ComposeTestCheckFunc(nothingHolds("sk-or-tf-only-0003"),
					resource.TestCheckResourceAttr("tex_model_key.openrouter", "last4", "0003")),
			}},
		})
	})
}

func TestModelKeyNamesAProviderGlenHas(t *testing.T) {
	t.Parallel()
	b := newBackend(startFake(t, "k"), "k", false)
	b.test(t, resource.TestCase{Steps: []resource.TestStep{{
		Config:      b.config("resource \"tex_model_key\" \"x\" {\n  model_provider = \"gemini\"\n  key_wo = \"k-0000-0000\"\n}\n"),
		PlanOnly:    true,
		ExpectError: saying(`provider "gemini" is not one Tex has a key for`),
	}}})
}

func TestAGitHubAppCredentialIsTaken(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.test(t, resource.TestCase{
			CheckDestroy: b.toolsGone("github"),
			Steps: []resource.TestStep{{
				Config: b.config(`
resource "tex_tool" "github" {
  name = "github"
  url  = "https://api.githubcopilot.com/mcp/"
  credential {
    kind      = "github-app"
    token_url = "https://api.github.com/app/installations/12345/access_tokens"
    client_id = "Iv23liExample0001"
    scopes    = ["tex", "tex-blog"]
  }
}
`),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("tex_tool.github", "credential.kind", "github-app"),
					resource.TestCheckResourceAttr("tex_tool.github", "credential.scopes.#", "2"),
				),
			}},
		})
	})
}

func TestACLIToolSignsInAsAGitHubApp(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.test(t, resource.TestCase{
			CheckDestroy: b.toolsGone("gh"),
			Steps: []resource.TestStep{{
				Config: b.config(`
resource "tex_tool" "gh" {
  name = "gh"
  cli {
    hosts = [{ host = "api.github.com" }, { host = "github.com", auth = "basic", user = "x-access-token" }]
  }
  credential {
    kind      = "github-app"
    token_url = "https://api.github.com/app/installations/12345/access_tokens"
    client_id = "Iv23liExample0001"
  }
}
`),
				Check: resource.TestCheckResourceAttr("tex_tool.gh", "credential.kind", "github-app"),
			}},
		})
	})
}

// appKey is a fresh GitHub App private key, PEM, as Tex parses one.
func appKey(t *testing.T) string {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
}

func ghAppAt(hosts, key string, version int) string {
	return fmt.Sprintf(`
resource "tex_tool" "gh" {
  name = "gh"
  cli {
    hosts = [%s]
  }
  credential {
    kind      = "github-app"
    token_url = "https://api.github.com/app/installations/12345/access_tokens"
    client_id = "Iv23liExample0001"
  }
  credential_wo         = %q
  credential_wo_version = %d
}
`, hosts, key, version)
}

func TestACLIToolsGitHubAppKeyMovesWithItsHosts(t *testing.T) {
	t.Parallel()
	first, second := appKey(t), appKey(t)
	const one, two = `{ host = "api.github.com" }`, `{ host = "api.github.com" }, { host = "uploads.github.com" }`
	eachBackend(t, func(t *testing.T, b backend) {
		b.test(t, resource.TestCase{
			CheckDestroy: b.toolsGone("gh"),
			Steps: []resource.TestStep{
				{Config: b.config(ghAppAt(one, first, 1))},
				{
					// Tex sends a key only to the hosts it was set for.
					Config:      b.config(ghAppAt(two, first, 1)),
					ExpectError: saying("remove the credential, change the tool, then set the credential again"),
				},
				{
					// With a new key, the provider removes the old one, moves the tool and sets it.
					Config: b.config(ghAppAt(two, second, 2)),
					Check:  resource.TestCheckResourceAttr("tex_tool.gh", "cli.hosts.#", "2"),
				},
			},
		})
	})
}

// An org that sets a tool's key on the tool's page leaves credential_wo
// out, so no file holds it (autopilot's tex-admin): Terraform keeps it.
func TestAToolCredentialSetOnItsPageIsKeptWithoutCredentialWO(t *testing.T) {
	t.Parallel()
	const tool = `
resource "tex_tool" "admin" {
  name = "admin"
  url  = "https://mcp.example.com/mcp"
  credential {
    kind = "api-key"
  }
}
`
	eachBackend(t, func(t *testing.T, b backend) {
		b.test(t, resource.TestCase{
			CheckDestroy: b.toolsGone("admin"),
			Steps: []resource.TestStep{
				{Config: b.config(tool)},
				{
					PreConfig: func() {
						if err := b.api.SetToolCredential(context.Background(), "admin", "set-on-its-page-0042"); err != nil {
							t.Fatal(err)
						}
					},
					Config:           b.config(tool),
					ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
					Check:            b.credentialIs("admin", "0042"),
				},
			},
		})
	})
}

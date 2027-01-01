package provider

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// glenHasPolicy checks the policy Tex holds for tickets' function for
// every agent, "" for none.
func (b backend) glenHasPolicy(function, want string) resource.TestCheckFunc {
	return b.glenHasAgentPolicy(function, "", want)
}

// glenHasAgentPolicy checks the one for agent alone, or for every agent
// when agent is "".
func (b backend) glenHasAgentPolicy(function, agent, want string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		policies, err := b.api.ToolPolicies(context.Background())
		if err != nil {
			return err
		}
		got := ""
		for _, p := range policies {
			if p.Server == "tickets" && p.Tool == function && deref(p.Agent) == agent {
				got = p.Policy
			}
		}
		if got != want {
			return fmt.Errorf("tickets' %s has policy %q for agent %q, want %q", function, got, agent, want)
		}
		return nil
	}
}

func policyConfig(policy string) string {
	return ticketsConfig("https://tickets.example/mcp") + fmt.Sprintf(`
resource "tex_tool_policy" "close" {
  tool     = tex_tool.tickets.name
  function = "close_ticket"
  policy   = %q
}
`, policy)
}

func TestToolPolicyIsSetChangedImportedAndPutBackOnDestroy(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.test(t, resource.TestCase{
			CheckDestroy: b.toolsGone("tickets"),
			Steps: []resource.TestStep{
				{
					Config: b.config(policyConfig("approve")),
					Check: resource.ComposeTestCheckFunc(
						b.glenHasPolicy("close_ticket", "approve"),
						resource.TestCheckResourceAttrSet("tex_tool_policy.close", "set_by"),
					),
				},
				{
					Config: b.config(policyConfig("never")),
					ConfigPlanChecks: resource.ConfigPlanChecks{
						PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("tex_tool_policy.close", plancheck.ResourceActionUpdate)},
					},
					Check: b.glenHasPolicy("close_ticket", "never"),
				},
				{
					ResourceName:                         "tex_tool_policy.close",
					ImportState:                          true,
					ImportStateId:                        "tickets/close_ticket",
					ImportStateVerify:                    true,
					ImportStateVerifyIdentifierAttribute: "function",
				},
				{
					// Changed in the console, Terraform puts it back.
					PreConfig: func() {
						auto := "auto"
						if err := b.api.PutToolPolicy(context.Background(), "tickets", "close_ticket", nil, &auto); err != nil {
							t.Fatal(err)
						}
					},
					Config: b.config(policyConfig("never")),
					Check:  b.glenHasPolicy("close_ticket", "never"),
				},
				{
					// Without the resource, the function is back on its tool's default.
					Config: b.config(ticketsConfig("https://tickets.example/mcp")),
					Check:  b.glenHasPolicy("close_ticket", ""),
				},
			},
		})
	})
}

func TestToolPolicyIsCheckedAtPlanAndGlenRefusesAnUnknownTool(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.test(t, resource.TestCase{
			Steps: []resource.TestStep{
				{
					Config:      b.config(policyConfig("sometimes")),
					PlanOnly:    true,
					ExpectError: saying(`policy "sometimes" is not auto, approve or never.`),
				},
				{
					Config:      b.config("resource \"tex_tool_policy\" \"x\" {\n  tool     = \"nowhere\"\n  function = \"f\"\n  policy   = \"never\"\n}\n"),
					ExpectError: saying("no tool named nowhere"),
				},
			},
		})
	})
}

func agentPolicyConfig(agentPolicy string) string {
	return policyConfig("approve") + fmt.Sprintf(`
resource "tex_agent" "closer" {
  name         = "closer"
  instructions = "Close tickets."
  model        = "claude-opus-5-5"
  tools {
    mcp = [{ server = tex_tool.tickets.name }]
  }
}

resource "tex_tool_policy" "closer_close" {
  tool     = tex_tool.tickets.name
  function = "close_ticket"
  agent    = tex_agent.closer.name
  policy   = %q
}
`, agentPolicy)
}

func TestAnAgentsToolPolicyIsItsOwnBesideTheOrgs(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.test(t, resource.TestCase{
			CheckDestroy: b.toolsGone("tickets"),
			Steps: []resource.TestStep{
				{
					Config: b.config(agentPolicyConfig("auto")),
					Check: resource.ComposeTestCheckFunc(
						b.glenHasPolicy("close_ticket", "approve"),
						b.glenHasAgentPolicy("close_ticket", "general.closer", "auto"),
						resource.TestCheckResourceAttr("tex_tool_policy.close", "policy", "approve"),
						resource.TestCheckResourceAttr("tex_tool_policy.closer_close", "policy", "auto"),
					),
				},
				{
					// The org's policy has the same function, so the
					// imported state is checked, not matched by function.
					ResourceName:  "tex_tool_policy.closer_close",
					ImportState:   true,
					ImportStateId: "tickets/close_ticket@closer",
					ImportStateCheck: func(states []*terraform.InstanceState) error {
						if len(states) != 1 {
							return fmt.Errorf("imported %d states, want 1", len(states))
						}
						got := states[0].Attributes
						if got["agent"] != "closer" || got["policy"] != "auto" || got["tool"] != "tickets" {
							return fmt.Errorf("imported %v, want closer's auto on tickets", got)
						}
						return nil
					},
				},
				{
					// Without the agent's resource, the agent is back on the org's.
					Config: b.config(policyConfig("approve")),
					Check: resource.ComposeTestCheckFunc(
						b.glenHasPolicy("close_ticket", "approve"),
						b.glenHasAgentPolicy("close_ticket", "general.closer", ""),
					),
				},
			},
		})
	})
}

func TestTexRefusesAPolicyForAnAgentWithoutTheTool(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.test(t, resource.TestCase{
			CheckDestroy: b.toolsGone("tickets"),
			Steps: []resource.TestStep{{
				Config: b.config(ticketsConfig("https://tickets.example/mcp") + `
resource "tex_agent" "other" {
  name         = "no-tickets"
  instructions = "x"
  model        = "claude-opus-5-5"
}

resource "tex_tool_policy" "x" {
  tool     = tex_tool.tickets.name
  function = "close_ticket"
  agent    = tex_agent.other.name
  policy   = "auto"
}
`),
				ExpectError: saying("agent no-tickets does not use the tool tickets"),
			}},
		})
	})
}

func TestAnAgentsAddTasksPolicyNeedsNoToolOfItsOwn(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.test(t, resource.TestCase{
			CheckDestroy: b.agentGone("patcher"),
			Steps: []resource.TestStep{{
				Config: b.config(`
resource "tex_agent" "patcher" {
  name         = "patcher"
  instructions = "Give each PR to the reviewer."
  model        = "claude-opus-5-5"
}

resource "tex_tool_policy" "patcher_add_tasks" {
  tool     = "tex"
  function = "add_tasks"
  agent    = tex_agent.patcher.name
  policy   = "auto"
}
`),
				Check: resource.TestCheckResourceAttr("tex_tool_policy.patcher_add_tasks", "policy", "auto"),
			}},
		})
	})
}

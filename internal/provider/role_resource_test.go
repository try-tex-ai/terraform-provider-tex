package provider

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

// roleConfig is the role security held by members.
func roleConfig(members ...string) string {
	quoted := make([]string, len(members))
	for i, m := range members {
		quoted[i] = fmt.Sprintf("%q", m)
	}
	return fmt.Sprintf(`
resource "tex_role" "security" {
  name        = "security"
  description = "Runs the alert agents."
  members     = [%s]
}
`, strings.Join(quoted, ", "))
}

// namedRoleConfig is that role, and an agent that names it in its
// allowed_message_senders, as one saved before project access was may.
func namedRoleConfig() string {
	return roleConfig() + `
resource "tex_agent" "triage" {
  name         = "triage"
  instructions = "Triage the alert.\n"
  model        = "claude-opus-5-5"
  allowed_message_senders = [tex_role.security.name]
}
`
}

func (b backend) glenHasRole(name, description string, members ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		got, err := b.api.GetRole(context.Background(), name)
		if err != nil {
			return err
		}
		if got.Description != description || !slices.Equal(got.Members, members) && len(got.Members)+len(members) > 0 {
			return fmt.Errorf("glen has role %s as %+v, want %q held by %v", name, got, description, members)
		}
		return nil
	}
}

func (b backend) glenAgentSenders(agent string, want ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		got, err := b.api.GetAgent(context.Background(), agent)
		if err != nil {
			return err
		}
		if !slices.Equal(got.Spec.AllowedMessageSenders, want) {
			return fmt.Errorf("glen has %s's allowed_message_senders as %v, want %v", agent, got.Spec.AllowedMessageSenders, want)
		}
		return nil
	}
}

func (b backend) roleGone(name string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if _, err := b.api.GetRole(context.Background(), name); !tex.IsNotFound(err) {
			return fmt.Errorf("role %s: want 404, got %v", name, err)
		}
		return nil
	}
}

func TestRoleHeldByMembers(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.seedMember(t, "ana@tf.example", "admin")
		b.seedMember(t, "ben@tf.example", "member")
		b.seedMember(t, "cy@tf.example", "member")
		b.test(t, resource.TestCase{
			CheckDestroy: b.roleGone("security"),
			Steps: []resource.TestStep{
				{
					Config: b.config(roleConfig("ben@tf.example")),
					Check:  b.glenHasRole("security", "Runs the alert agents.", "ben@tf.example"),
				},
				{
					Config: b.config(roleConfig("cy@tf.example", "ben@tf.example")),
					Check:  b.glenHasRole("security", "Runs the alert agents.", "ben@tf.example", "cy@tf.example"),
				},
				{
					Config: b.config(roleConfig()),
					Check:  b.glenHasRole("security", "Runs the alert agents."),
				},
				{
					ResourceName:                         "tex_role.security",
					ImportState:                          true,
					ImportStateId:                        "security",
					ImportStateVerify:                    true,
					ImportStateVerifyIdentifierAttribute: "name",
				},
				{
					Config:      b.config(roleConfig("dee@tf.example")),
					ExpectError: regexp.MustCompile(`dee@tf.example\s+is\s+not\s+a\s+member\s+of\s+this\s+org`),
				},
			},
		})
	})
}

// memberRoleConfig is a role held by the members of tex_member.ben.
const memberRoleConfig = `
resource "tex_member" "ben" {
  email = "ben@tf.example"
  role  = "member"
}

resource "tex_role" "security" {
  name    = "security"
  members = [tex_member.ben.email]
}
`

// Terraform knows no resource's attributes while it validates, so a
// reference in members is unknown then, whoever it names.
func TestRoleMembersFromATexMember(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.seedMember(t, "ana@tf.example", "admin")
		b.seedMember(t, "ben@tf.example", "member")
		b.test(t, resource.TestCase{
			Steps: []resource.TestStep{
				{
					Config:             b.config(memberRoleConfig),
					ResourceName:       "tex_member.ben",
					ImportState:        true,
					ImportStateId:      "ben@tf.example",
					ImportStatePersist: true,
				},
				{
					Config: b.config(memberRoleConfig),
					Check:  b.glenHasRole("security", "", "ben@tf.example"),
				},
			},
		})
	})
}

// A new tex_member is an invitation, which holds no role until it is
// accepted. The first apply invites and says so; one after the person
// joins makes the role.
func TestRoleHeldByANewMemberWaitsForThemToJoin(t *testing.T) {
	t.Parallel()
	b := newBackend(startFake(t, "key"), "key", false)
	b.seedMember(t, "ana@tf.example", "admin")
	b.test(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config:      b.config(memberRoleConfig),
				ExpectError: regexp.MustCompile(`no\s+role:\s+ben@tf.example.\s+Once\s+they\s+join,\s+apply\s+again`),
			},
			{
				PreConfig: func() { b.seedMember(t, "ben@tf.example", "member") },
				Config:    b.config(memberRoleConfig),
				Check:     b.glenHasRole("security", "", "ben@tf.example"),
			},
		},
	})
}

// Only the stand-in, whose access is off, still lets an agent start to name a
// role. An agent that named one before goes on naming it.
func TestRoleAnAgentNamesStays(t *testing.T) {
	t.Parallel()
	b := newBackend(startFake(t, "key"), "key", false)
	b.seedMember(t, "ana@tf.example", "admin")
	b.test(t, resource.TestCase{
		Steps: []resource.TestStep{
			{Config: b.config(namedRoleConfig()), Check: b.glenAgentSenders("triage", "security")},
			{
				// The agent outlives the apply, so the role it names does too.
				Config: b.config(`
removed {
  from = tex_agent.triage
  lifecycle {
    destroy = false
  }
}
`),
				ExpectError: regexp.MustCompile(`role\s+security\s+may\s+message\s+triage`),
			},
			{
				Config: b.config(`
removed {
  from = tex_agent.triage
  lifecycle {
    destroy = false
  }
}

removed {
  from = tex_role.security
  lifecycle {
    destroy = false
  }
}
`),
				Check: b.glenHasRole("security", "Runs the alert agents."),
			},
		},
	})
}

func TestAnAgentDoesNotStartToNameRoles(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.withAccess()
		b.test(t, resource.TestCase{Steps: []resource.TestStep{{
			Config: b.config(`
resource "tex_agent" "triage" {
  name         = "triage"
  instructions = "Triage the alert.\n"
  model        = "claude-opus-5-5"
  allowed_message_senders = ["security"]
}
`),
			ExpectError: regexp.MustCompile(`cannot\s+start\s+to\s+name\s+roles`),
		}}})
	})
}

func TestRoleConfigIsCheckedAtPlan(t *testing.T) {
	t.Parallel()
	b := newBackend(startFake(t, "key"), "key", false)
	for _, c := range []struct{ name, want string }{
		{"admin", `is\s+built\s+in`},
		{"Security", `is\s+not\s+a\s+role\s+name`},
		{"on--call", `is\s+not\s+a\s+role\s+name`},
	} {
		b.test(t, resource.TestCase{Steps: []resource.TestStep{{
			Config:      b.config(fmt.Sprintf("resource \"tex_role\" \"x\" {\n  name = %q\n}\n", c.name)),
			ExpectError: regexp.MustCompile(c.want),
		}}})
	}
}

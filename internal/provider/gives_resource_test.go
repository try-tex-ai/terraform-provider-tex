package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

func init() { inUseWait = 2 * time.Second }

// withAccess is b with the org's project access on, as every org of a real Tex
// has it.
func (b backend) withAccess() *fakeGlen {
	if b.real {
		return nil
	}
	v, _ := fakes.Load(b.url)
	f := v.(*fakeGlen)
	// General starts with every tool, as in a new org.
	f.access = &fakeAccess{projects: map[gift]bool{}, roles: map[gift]bool{}, all: map[gift]bool{{to: tex.General, kind: tex.KindTool}: true}}
	return f
}

// given gives everyone, and General, each of things of kind, as someone does
// in the console before Terraform runs.
func (b backend) given(t *testing.T, kind string, things ...string) {
	t.Helper()
	ctx := context.Background()
	for _, thing := range things {
		if kind != tex.KindKnowledgeBase {
			if err := b.api.GiveRole(ctx, "member", kind, thing); err != nil {
				t.Fatal(err)
			}
		}
		if err := b.api.GiveProject(ctx, tex.General, kind, thing); err != nil {
			t.Fatal(err)
		}
	}
}

func (b backend) projectHas(id, kind, name string, want bool) resource.TestCheckFunc {
	return func(*terraform.State) error {
		uses, err := b.api.GetProjectUses(context.Background(), id)
		if err != nil {
			return err
		}
		if got := uses.Of(kind).Has(name); got != want {
			return fmt.Errorf("project %s has %s %s: %v, want %v", id, kind, name, got, want)
		}
		return nil
	}
}

func (b backend) noRoleHas(kind, name string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if roles, err := b.api.RolesWith(context.Background(), kind, name); err != nil || len(roles) > 0 {
			return fmt.Errorf("%s %s: roles %v have it, %v", kind, name, roles, err)
		}
		return nil
	}
}

const aBase = `
resource "tex_knowledge_base" "runbooks" {
  name        = "runbooks"
  description = "How we run our services."

  curator {
    model          = "claude-sonnet-5-5"
    tokens_per_day = 500000
  }
}
`

func baseGift(project string) string {
	return fmt.Sprintf(`
resource "tex_project_knowledge_base" "runbooks" {
  project        = %q
  knowledge_base = tex_knowledge_base.runbooks.name
}
`, project)
}

func onCall(project, body string) string {
	return fmt.Sprintf(`
resource "tex_agent" "on_call" {
  name         = "on-call"
  model        = "claude-opus-5-5"
  instructions = "Look into the page."
  project      = %q
%s
}
`, project, body)
}

const readsGift = `  knowledge_base = tex_project_knowledge_base.runbooks.knowledge_base`

// One file makes a knowledge base, gives it to a project and makes the agent
// that reads it, in one apply, and takes them all down in one.
func TestAKnowledgeBaseItsGiftAndItsAgentApplyAtOnce(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.withAccess()
		id := b.withProjects(t)
		const at = "tex_project_knowledge_base.runbooks"
		whole := aBase + baseGift("security") + onCall("security", readsGift)
		b.test(t, resource.TestCase{
			CheckDestroy: b.projectHas(id, tex.KindKnowledgeBase, "runbooks", false),
			Steps: []resource.TestStep{
				{
					Config: b.config(whole),
					Check: resource.ComposeTestCheckFunc(
						b.projectHas(id, tex.KindKnowledgeBase, "runbooks", true),
						b.projectHas(tex.General, tex.KindKnowledgeBase, "runbooks", false),
						resource.TestCheckResourceAttr(at, "project_id", id),
					),
				},
				{Config: b.config(whole), ConfigPlanChecks: noChange()},
				{
					ResourceName: at, ImportState: true, ImportStateId: "Security/runbooks",
					ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "project_id",
					ImportStateVerifyIgnore: []string{"project"},
				},
				// The same project by its id is no other.
				{
					Config: b.config(aBase + baseGift(id) + onCall("security", readsGift)),
					ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(at, plancheck.ResourceActionUpdate)}},
				},
				// Its agent still reads it.
				{
					Config:      b.config(aBase + onCall("security", `  knowledge_base = "runbooks"`)),
					ExpectError: regexp.MustCompile(`(?s)still use the\s+knowledge base\s+runbooks.*on-call`),
				},
				// The agent lets go of it and the gift goes, in one apply.
				{
					Config: b.config(aBase + onCall("security", "")),
					Check:  b.projectHas(id, tex.KindKnowledgeBase, "runbooks", false),
				},
			},
		})
	})
}

// A project is given a tool once one of its roles has it, all in one plan.
func TestAToolGoesToARoleThenAProjectThenItsAgent(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.withAccess()
		id := b.withProjects(t)
		const tickets = `
resource "tex_tool" "tickets" {
  name = "tickets"
  url  = "https://mcp.example.com/tickets"
}
`
		const toRole = `
resource "tex_role_tool" "tickets" {
  role = "member"
  tool = tex_tool.tickets.name
}
`
		toProject := func(tool string) string {
			return fmt.Sprintf("resource \"tex_project_tool\" \"tickets\" {\n  project = \"security\"\n  tool = %s\n}\n", tool)
		}
		agent := onCall("security", "  tools {\n    mcp = [{ server = tex_project_tool.tickets.tool }]\n  }")
		whole := tickets + toRole + toProject("tex_role_tool.tickets.tool") + agent
		b.test(t, resource.TestCase{
			Steps: []resource.TestStep{
				// No role of the project's has it.
				{Config: b.config(tickets + toProject("tex_tool.tickets.name")), ExpectError: regexp.MustCompile(`(?s)role.*tickets`)},
				{Config: b.config(whole), Check: b.projectHas(id, tex.KindTool, "tickets", true)},
				{Config: b.config(whole), ConfigPlanChecks: noChange()},
				{ResourceName: "tex_role_tool.tickets", ImportState: true, ImportStateId: "member/tickets",
					ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "tool"},
				{Config: b.config(tickets), Check: resource.ComposeTestCheckFunc(
					b.projectHas(id, tex.KindTool, "tickets", false), b.noRoleHas(tex.KindTool, "tickets"))},
			},
		})
	})
}

// General has every tool from its start: giving it one changes nothing there,
// and a destroy leaves it, with a warning.
func TestAProjectWithEveryToolKeepsThem(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.withAccess()
		whole := `
resource "tex_tool" "tickets" {
  name = "tickets"
  url  = "https://mcp.example.com/tickets"
}
resource "tex_project_tool" "tickets" {
  project = "general"
  tool    = tex_tool.tickets.name
}
`
		tool, _, _ := strings.Cut(whole, "resource \"tex_project_tool\"")
		b.test(t, resource.TestCase{
			CheckDestroy: b.toolsGone("tickets"),
			Steps: []resource.TestStep{
				{Config: b.config(whole)},
				{Config: b.config(whole), ConfigPlanChecks: noChange()},
				{Config: b.config(tool), Check: b.projectHas(tex.General, tex.KindTool, "tickets", true)},
			},
		})
	})
}

// Many gifts to one project in one apply all stay.
func TestGiftsMadeAtOnceAllStay(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.withAccess()
		id := b.withProjects(t)
		const many = `
resource "tex_knowledge_base" "all" {
  count       = 8
  name        = "base-${count.index}"
  description = "One of many."

  curator {
    model          = "claude-sonnet-5-5"
    tokens_per_day = 500000
  }
}
resource "tex_project_knowledge_base" "all" {
  count          = 8
  project        = "security"
  knowledge_base = tex_knowledge_base.all[count.index].name
}
`
		var all []resource.TestCheckFunc
		for i := range 8 {
			all = append(all, b.projectHas(id, tex.KindKnowledgeBase, fmt.Sprintf("base-%d", i), true))
		}
		b.test(t, resource.TestCase{Steps: []resource.TestStep{
			{Config: b.config(many), Check: resource.ComposeTestCheckFunc(all...)},
			{Config: b.config(many), ConfigPlanChecks: noChange()},
		}})
	})
}

// Feeds, sources and channels, to a role and to a project.
func TestAFeedASourceAndAChannelStartAgentsOfAProject(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.withAccess()
		id := b.withProjects(t)
		const given = `
resource "tex_feed" "news" {
  name   = "news"
  format = "rss"
  url    = "https://example.com/feed"
}
resource "tex_role_feed" "news" {
  role = "member"
  feed = tex_feed.news.name
}
resource "tex_project_feed" "news" {
  project = "security"
  feed    = tex_role_feed.news.feed
}
resource "tex_role_source" "github" {
  role   = "member"
  source = "github"
}
resource "tex_project_source" "github" {
  project = "security"
  source  = tex_role_source.github.source
}
resource "tex_role_slack_channel" "alerts" {
  role    = "member"
  channel = "C0123ABCD"
}
resource "tex_project_slack_channel" "alerts" {
  project = "security"
  channel = tex_role_slack_channel.alerts.channel
}
`
		whole := given + onCall("security", `
  trigger {
    feed = tex_project_feed.news.feed
  }
  trigger {
    webhook = "${tex_project_source.github.source}:pull_request"
  }
  trigger {
    slack = tex_project_slack_channel.alerts.channel
  }`)
		b.test(t, resource.TestCase{Steps: []resource.TestStep{
			{
				Config:      b.config("resource \"tex_role_source\" \"x\" {\n  role = \"member\"\n  source = \"feed/news\"\n}\n"),
				ExpectError: regexp.MustCompile("github, stripe, hook or mail"),
			},
			{
				Config:      b.config("resource \"tex_role_slack_channel\" \"x\" {\n  role = \"member\"\n  channel = \"#alerts\"\n}\n"),
				ExpectError: regexp.MustCompile("C0123ABCD"),
			},
			{Config: b.config(whole), Check: resource.ComposeTestCheckFunc(
				b.projectHas(id, tex.KindSource, "feed/news", true),
				b.projectHas(id, tex.KindSource, "github", true),
				b.projectHas(id, tex.KindSlackChannel, "C0123ABCD", true),
			)},
			{ResourceName: "tex_role_feed.news", ImportState: true, ImportStateId: "member/news",
				ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "feed"},
			{ResourceName: "tex_project_feed.news", ImportState: true, ImportStateId: "security/news",
				ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "feed"},
			{Config: b.config(whole), ConfigPlanChecks: noChange()},
		}})
	})
}

// What Tex gave a project itself is no change of Terraform's until a file
// names it, and naming it changes nothing in Tex.
func TestWhatTexGaveIsTakenUpWithNoChange(t *testing.T) {
	t.Parallel()
	key := randomKey(t)
	b := newBackend(startFake(t, key), key, false)
	f := b.withAccess()
	id := b.withProjects(t)
	f.access.all[gift{to: id, kind: tex.KindKnowledgeBase}] = true
	whole := aBase + onCall("security", `  knowledge_base = tex_knowledge_base.runbooks.name`)
	gifted := aBase + baseGift("security") + onCall("security", readsGift)
	b.test(t, resource.TestCase{Steps: []resource.TestStep{
		{Config: b.config(whole)},
		{Config: b.config(whole), ConfigPlanChecks: noChange()},
		{Config: b.config(gifted)},
		{Config: b.config(gifted), ConfigPlanChecks: noChange()},
	}})
}

// A plan passes, with a warning, when its agent uses what the project does not
// have, and the apply is refused.
func TestAnAgentWhoseProjectLacksItsKnowledgeBaseIsRefusedAtApply(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.withAccess()
		b.withProjects(t)
		whole := aBase + onCall("security", `  knowledge_base = tex_knowledge_base.runbooks.name`)
		b.test(t, resource.TestCase{Steps: []resource.TestStep{
			{Config: b.config(aBase)},
			{Config: b.config(whole), PlanOnly: true, ExpectNonEmptyPlan: true},
			{Config: b.config(whole), ExpectError: regexp.MustCompile(`(?s)runbooks`)},
		}})
	})
}

// A gift someone took back in the console is given again.
func TestAGiftTakenInTheConsoleIsGivenAgain(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.withAccess()
		id := b.withProjects(t)
		whole := aBase + baseGift("security")
		b.test(t, resource.TestCase{Steps: []resource.TestStep{
			{Config: b.config(whole)},
			{
				PreConfig: func() {
					if err := b.api.TakeFromProject(context.Background(), id, tex.KindKnowledgeBase, "runbooks"); err != nil {
						t.Fatal(err)
					}
				},
				Config: b.config(whole),
				Check:  b.projectHas(id, tex.KindKnowledgeBase, "runbooks", true),
			},
		}})
	})
}

// A feed's source keeps its slash in a path, and nothing else in a name does
// harm there.
func TestAThingsPath(t *testing.T) {
	t.Parallel()
	key := randomKey(t)
	b := newBackend(startFake(t, key), key, false)
	b.withAccess()
	err := b.api.GiveProject(context.Background(), tex.General, tex.KindSource, "feed/a?b")
	if !tex.HasStatus(err, http.StatusNotFound) || !strings.Contains(err.Error(), "feed/a?b") {
		t.Fatalf("got %v", err)
	}
}

// A Tex from before the routes is said to be old, and a destroy there is no
// quiet success.
func TestATexWithoutTheRoutesIsSaidToBeOld(t *testing.T) {
	t.Parallel()
	empty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }))
	t.Cleanup(empty.Close)
	c, ctx := tex.NewClient(empty.URL, "key"), context.Background()
	for _, err := range []error{
		c.GiveProject(ctx, tex.General, tex.KindTool, "tickets"),
		c.TakeFromProject(ctx, tex.General, tex.KindTool, "tickets"),
		c.GiveRole(ctx, "member", tex.KindTool, "tickets"),
		c.TakeFromRole(ctx, "member", tex.KindTool, "tickets"),
	} {
		if !errors.Is(err, tex.ErrOldTex) || tex.IsNotFound(err) {
			t.Errorf("got %v", err)
		}
	}
}

// A thing can go before its gift does: the gift is then gone too, and taking it
// again is no error.
func TestAGiftWhoseThingIsGoneIsGone(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.withAccess()
		id := b.withProjects(t)
		whole := aBase + baseGift("security")
		b.test(t, resource.TestCase{Steps: []resource.TestStep{
			{Config: b.config(whole)},
			{
				PreConfig: func() {
					ctx := context.Background()
					if err := b.api.DeleteKnowledgeBase(ctx, "runbooks"); err != nil {
						t.Fatal(err)
					}
					if err := b.api.TakeFromProject(ctx, id, tex.KindKnowledgeBase, "runbooks"); err != nil {
						t.Fatal(err)
					}
				},
				Config: b.config(""),
			},
			{Config: b.config(whole), Check: b.projectHas(id, tex.KindKnowledgeBase, "runbooks", true)},
		}})
	})
}

// An agent that names a gift moves to another knowledge base, and then to that
// one under a new name, each in one apply.
func TestAnAgentMovesWithItsGift(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.withAccess()
		id := b.withProjects(t)
		other := func(name string) string {
			return strings.NewReplacer(`"runbooks"`, `"other"`, `name        = "runbooks"`, fmt.Sprintf("name        = %q", name)).Replace(aBase)
		}
		gift := func(of string) string {
			return fmt.Sprintf(`
resource "tex_project_knowledge_base" "it" {
  project        = "security"
  knowledge_base = tex_knowledge_base.%s.name

  lifecycle {
    create_before_destroy = true
  }
}
`, of)
		}
		agent := onCall("security", `  knowledge_base = tex_project_knowledge_base.it.knowledge_base`)
		has := func(name string, want bool) resource.TestCheckFunc {
			return b.projectHas(id, tex.KindKnowledgeBase, name, want)
		}
		b.test(t, resource.TestCase{Steps: []resource.TestStep{
			{Config: b.config(aBase + other("other") + gift("runbooks") + agent)},
			{Config: b.config(aBase + other("other") + gift("other") + agent),
				Check: resource.ComposeTestCheckFunc(has("other", true), has("runbooks", false))},
			{Config: b.config(aBase + other("renamed") + gift("other") + agent),
				Check: resource.ComposeTestCheckFunc(has("renamed", true), has("other", false))},
		}})
	})
}

func TestAWarningSaysHowToGiveOnlyWhatAProjectLacks(t *testing.T) {
	t.Parallel()
	_, lacks := agentWarning("a", "project General does not have knowledge base wiki; an admin gives it")
	if !strings.Contains(lacks, "tex_project_knowledge_base") {
		t.Error(lacks)
	}
	const key = "the org has no OpenRouter key"
	if _, got := agentWarning("a", key); got != key {
		t.Error(got)
	}
}

// A new tool no role has saves into an agent of General, whose runs cannot use
// it: the apply says so, and how to mend it.
func TestASaveSaysThatNoRoleHasTheTool(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		if !b.real {
			t.Skip("the warning is Tex's own")
		}
		ctx := context.Background()
		if _, err := b.api.PutTool(ctx, tex.ToolSpec{Name: "tickets", URL: str("https://tickets.example/mcp")}); err != nil {
			t.Fatal(err)
		}
		r := &agentResource{client: b.api}
		var schema fwresource.SchemaResponse
		r.Schema(ctx, fwresource.SchemaRequest{}, &schema)
		saved := func() string {
			state := tfsdk.State{Schema: schema.Schema, Raw: tftypes.NewValue(schema.Schema.Type().TerraformType(ctx), nil)}
			if _, err := b.api.PutAgent(ctx, tex.AgentSpec{Agent: "triage", Instructions: "x", Model: "claude-opus-5-5", Tools: tex.Tools{MCP: []tex.McpUse{{Server: "tickets"}}}}); err != nil {
				t.Fatal(err)
			}
			a, err := b.api.GetAgent(ctx, "triage")
			if err != nil {
				t.Fatal(err)
			}
			var diags diag.Diagnostics
			m := canonicalModel(a)
			m.ID = types.StringValue("general.triage")
			r.put(ctx, m, false, &state, &diags)
			if diags.HasError() {
				t.Fatal(diags)
			}
			return fmt.Sprint(diags.Warnings())
		}
		if got := saved(); !strings.Contains(got, "no role of project General has the tool tickets") || !strings.Contains(got, "tex_role_tool") {
			t.Errorf("got %s", got)
		}
		if err := b.api.GiveRole(ctx, "member", tex.KindTool, "tickets"); err != nil {
			t.Fatal(err)
		}
		if got := saved(); strings.Contains(got, "no role") {
			t.Errorf("got %s", got)
		}
	})
}

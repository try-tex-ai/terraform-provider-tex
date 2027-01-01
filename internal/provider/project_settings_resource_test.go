package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

const atSettings = "tex_project_settings.security"

func settings(body string) string {
	return fmt.Sprintf("resource \"tex_project_settings\" \"security\" {\n  %s\n}\n", body)
}

func skillBlockOf(name, text string) string {
	md := fmt.Sprintf("---\nname: %s\ndescription: What it is for.\n---\n%s\n", name, text)
	return fmt.Sprintf("  skill {\n    name  = %q\n    files = { \"SKILL.md\" = %q }\n  }\n", name, md)
}

// gives checks what a project, by id, gives its agents: its instructions, whom
// it mails and its skills by name.
func (b backend) gives(id, instructions string, mails []string, skills ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		got, err := b.api.GetShared(context.Background(), id)
		if err != nil {
			return err
		}
		var to, names []string
		if got.Notify != nil && got.Notify.Email != nil {
			to = got.Notify.Email.To
		}
		for _, k := range got.Skills {
			names = append(names, k.Name)
		}
		if got.Instructions != instructions || !slices.Equal(to, mails) || !slices.Equal(names, skills) {
			return fmt.Errorf("%s gives %q, mails %v, skills %v; want %q, %v, %v", id, got.Instructions, to, names, instructions, mails, skills)
		}
		return nil
	}
}

func (b backend) saves(t *testing.T, id string, e tex.SharedEdit) func() {
	return func() {
		if _, err := b.api.PutShared(context.Background(), id, e); err != nil {
			t.Fatal(err)
		}
	}
}

func action(a plancheck.ResourceActionType) resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(atSettings, a)}}
}

func TestAProjectsSettingsAreSetImportedAndTakenOffOnDestroy(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		id := b.withProjects(t)
		b.seedMember(t, "ana@tf.example", "member")
		text := "project = \"security\"\n  instructions = \"Be brief.\\n\"\n"
		notify := "  notify {\n    email {\n      to = [\"Ana@TF.example\"]\n      on = [\"failed\"]\n    }\n  }\n"
		all := text + notify + skillBlockOf("style", "Short.") + skillBlockOf("orders", "Ask.")
		config := func(body string) string { return b.config(settings(body)) }
		ana := []string{"ana@tf.example"}
		mails := tex.Notify{Email: &tex.EmailNotify{To: []string{"ana@tf.example"}, On: []string{"failed"}}}
		theirs, none := "Theirs.", ""
		b.test(t, resource.TestCase{
			CheckDestroy: b.gives(id, "", nil),
			Steps: []resource.TestStep{
				{
					Config: config(all),
					Check: resource.ComposeTestCheckFunc(
						b.gives(id, "Be brief.", ana, "style", "orders"),
						resource.TestCheckResourceAttr(atSettings, "project_id", id),
					),
				},
				// Tex trims the text and has the member's own address, which is no difference.
				{Config: config(all), ConfigPlanChecks: noChange()},
				{
					ResourceName: atSettings, ImportState: true, ImportStateId: id,
					ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "project_id",
					// As Tex writes them, and by the id it was imported by.
					ImportStateVerifyIgnore: []string{"project", "instructions", "notify.email.to.0"},
				},
				// One changed in the console is put back.
				{
					PreConfig: b.saves(t, id, tex.SharedEdit{Instructions: &theirs}),
					Config:    config(all), ConfigPlanChecks: action(plancheck.ResourceActionUpdate),
					Check: b.gives(id, "Be brief.", ana, "style", "orders"),
				},
				{
					PreConfig: b.saves(t, id, tex.SharedEdit{Instructions: &none}),
					Config:    config(all), ConfigPlanChecks: action(plancheck.ResourceActionUpdate),
					Check: b.gives(id, "Be brief.", ana, "style", "orders"),
				},
				// One taken out of the configuration is taken off, and then the console's.
				{Config: config(text + skillBlockOf("orders", "Ask.")), Check: b.gives(id, "Be brief.", nil, "orders")},
				{
					PreConfig: b.saves(t, id, tex.SharedEdit{Notify: &mails}),
					Config:    config(text + skillBlockOf("orders", "Ask.")), ConfigPlanChecks: noChange(),
				},
				{Config: config(text), Check: b.gives(id, "Be brief.", ana)},
				// The same project by its id takes nothing off it.
				{
					Config:           config(strings.Replace(text, "security", id, 1)),
					ConfigPlanChecks: action(plancheck.ResourceActionUpdate),
					Check:            b.gives(id, "Be brief.", ana),
				},
				{
					Config:           config(strings.Replace(text, "security", "general", 1)),
					ConfigPlanChecks: action(plancheck.ResourceActionReplace),
					Check:            resource.ComposeTestCheckFunc(b.gives(id, "", ana), b.gives(tex.General, "Be brief.", nil)),
				},
				// What the console set is left at the end, taken off here for the last check.
				{
					PreConfig: b.saves(t, id, tex.SharedEdit{Notify: &tex.Notify{}}),
					Config:    config(strings.Replace(text, "security", "general", 1)),
				},
			},
		})
		if err := b.gives(tex.General, "", nil)(nil); err != nil {
			t.Error(err)
		}
	})
}

func TestAProjectsSettingsInTexAlreadyAreImported(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		id := b.withProjects(t)
		had := "Had."
		b.saves(t, id, tex.SharedEdit{Instructions: &had})()
		b.test(t, resource.TestCase{Steps: []resource.TestStep{
			{
				Config:      b.config(settings("project = \"Security\"\n  instructions = \"New.\"")),
				ExpectError: regexp.MustCompile("gives\\s+its\\s+agents\\s+other\\s+instructions"),
			},
			// One that it has none of is set beside them, and destroyed without them.
			{
				Config: b.config(settings("project = \"Security\"\n" + skillBlockOf("style", "Short."))),
				Check:  b.gives(id, "Had.", nil, "style"),
			},
		}})
		if err := b.gives(id, "Had.", nil)(nil); err != nil {
			t.Error(err)
		}
	})
}

func TestProjectSettingsThatSayNothingAreRefused(t *testing.T) {
	t.Parallel()
	key := randomKey(t)
	b := newBackend(startFake(t, key), key, false)
	b.withProjects(t)
	refuses := func(body, why string) resource.TestStep {
		return resource.TestStep{Config: b.config(settings("project = \"Security\"\n" + body)), ExpectError: regexp.MustCompile(why)}
	}
	b.test(t, resource.TestCase{Steps: []resource.TestStep{
		refuses("", "Nothing to set"),
		refuses("instructions = \" \\n\"", "Empty instructions"),
		refuses("notify {}", "Empty notify"),
		refuses("notify {\n email {\n to = []\n }\n }", "Empty notify.email.to"),
		refuses("notify {\n email {\n on = [\"failed\"]\n }\n }", "Missing notify.email.to"),
		refuses("notify {\n slack {\n on = [\"failed\"]\n }\n }", "Missing notify.slack.channel"),
		refuses("notify {\n slack {\n channel = \"C0123ABCD\"\n post_to = {}\n }\n }", "Unsupported argument"),
		refuses("skill {\n name = \"a\"\n files = {}\n executable = [\"x\"]\n }", "executable names x"),
		{Config: b.config(strings.Replace(settings("project = \"nowhere\"\n instructions = \"x\""), "security", "nowhere", 1)), ExpectError: regexp.MustCompile("no project \"nowhere\"")},
	}})
}

// What someone set in the console since is not written over, nor is what another
// project has, whose first project keeps what it had.
func TestAProjectsSettingsFromTheConsoleAreNotWrittenOver(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		id := b.withProjects(t)
		b.seedMember(t, "ana@tf.example", "member")
		theirs, none := "Theirs.", ""
		mails := tex.Notify{Email: &tex.EmailNotify{To: []string{"ana@tf.example"}, On: []string{"failed"}}}
		brief := "project = \"Security\"\n  instructions = \"Be brief.\"\n"
		mail := func(on string) string {
			return "  notify {\n    email {\n      to = [\"ana@tf.example\"]\n      on = [\"" + on + "\"]\n    }\n  }\n"
		}
		ana := []string{"ana@tf.example"}
		b.test(t, resource.TestCase{Steps: []resource.TestStep{
			{Config: b.config(settings(brief)), Check: b.gives(id, "Be brief.", nil)},
			{
				PreConfig:   b.saves(t, id, tex.SharedEdit{Notify: &mails}),
				Config:      b.config(settings(brief + mail("finished"))),
				ExpectError: regexp.MustCompile(`other\s+notify\s+already`),
			},
			// The same as they set is taken over.
			{Config: b.config(settings(brief + mail("failed"))), Check: b.gives(id, "Be brief.", ana)},
			{
				PreConfig:   b.saves(t, tex.General, tex.SharedEdit{Instructions: &theirs}),
				Config:      b.config(settings(strings.Replace(brief, "Security", "general", 1))),
				ExpectError: regexp.MustCompile(`other\s+instructions\s+already`),
			},
			{Config: b.config(settings(brief)), Check: resource.ComposeTestCheckFunc(b.gives(id, "Be brief.", nil), b.gives(tex.General, "Theirs.", nil))},
			// A new name in Tex is the same project.
			{
				PreConfig: func() {
					if b.real {
						b.send(t, http.MethodPut, "/v1/projects/"+id, `{"name": "Defense"}`)
						return
					}
					v, _ := fakes.Load(b.url)
					v.(*fakeGlen).projects[id] = "Defense"
				},
				Config:           b.config(settings(strings.Replace(brief, "Security", "Defense", 1))),
				ConfigPlanChecks: action(plancheck.ResourceActionUpdate),
				Check:            b.gives(id, "Be brief.", nil),
			},
		}})
		b.saves(t, tex.General, tex.SharedEdit{Instructions: &none})()
	})
}

// Two resources may each manage some of a project's, made at the same time.
func TestTwoResourcesShareAProject(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		id := b.withProjects(t)
		one := settings("project = \"Security\"\n  instructions = \"Be brief.\"")
		two := strings.Replace(settings("project = \"Security\"\n"+skillBlockOf("style", "Short.")), "\"security\"", "\"skills\"", 1)
		b.test(t, resource.TestCase{
			CheckDestroy: b.gives(id, "", nil),
			Steps: []resource.TestStep{
				{Config: b.config(one + two), Check: b.gives(id, "Be brief.", nil, "style")},
				{Config: b.config(one + two), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			},
		})
	})
}

// A value known only at the apply that turns out to say nothing is refused
// before anything is saved.
func TestAProjectsSettingKnownAtTheApplyThatSaysNothingIsRefused(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		id := b.withProjects(t)
		late := "resource \"terraform_data\" \"to\" {\n  input = []\n}\n"
		b.test(t, resource.TestCase{Steps: []resource.TestStep{{
			Config:      b.config(late + settings("project = \"Security\"\n  instructions = \"Be brief.\"\n  notify {\n    email {\n      to = terraform_data.to.output\n    }\n  }\n")),
			ExpectError: regexp.MustCompile("Empty notify.email.to"),
		}}})
		if err := b.gives(id, "", nil)(nil); err != nil {
			t.Error(err)
		}
	})
}

// A channel that runs post to is one the project has.
func TestAProjectsRunsPostToItsChannel(t *testing.T) {
	t.Parallel()
	key := randomKey(t)
	b := newBackend(startFake(t, key), key, false)
	id := b.withProjects(t)
	config := b.config(settings("project = \"Security\"\n  notify {\n    slack {\n      channel = \"C0123ABCD\"\n      on = [\"failed\"]\n    }\n  }\n"))
	moved := tex.Notify{Slack: &tex.SlackNotify{Channel: "C0999ABCD"}}
	posts := func(*terraform.State) error {
		got, err := b.api.GetShared(context.Background(), id)
		if err == nil && (got.Notify == nil || got.Notify.Slack == nil || got.Notify.Slack.Channel != "C0123ABCD") {
			err = fmt.Errorf("it posts to %+v", got.Notify)
		}
		return err
	}
	b.test(t, resource.TestCase{Steps: []resource.TestStep{
		{Config: config, Check: posts},
		{Config: config, ConfigPlanChecks: noChange()},
		{PreConfig: b.saves(t, id, tex.SharedEdit{Notify: &moved}), Config: config, Check: posts},
	}})
}

// Of two agents of one name, each in a project of its own, each leaves out its own.
func TestEachOfTwoAgentsOfOneNameLeavesOutItsOwn(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		its := b.withProjects(t) + ".captain"
		out := func(config, names string) string {
			return strings.Replace(config, "instructions = ", "leaves_out = ["+names+"]\n  instructions = ", 1)
		}
		config := b.config(out(captainIn("general", "", "General's"), `"skills"`) + out(captainIn("security", "Security", "Security's"), `"notify"`))
		b.test(t, resource.TestCase{Steps: []resource.TestStep{
			{Config: config, Check: func(*terraform.State) error {
				for id, want := range map[string]string{"general.captain": "skills", its: "notify"} {
					a, err := b.api.GetAgent(context.Background(), id)
					if err != nil {
						return err
					}
					if got := a.Spec.LeavesOut; got == nil || !slices.Equal(*got, []string{want}) {
						return fmt.Errorf("%s leaves out %v, want %s", id, got, want)
					}
				}
				return nil
			}},
			{Config: config, ConfigPlanChecks: noChange()},
			{ResourceName: "tex_agent.security", ImportState: true, ImportStateId: its, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"project"}},
		}})
	})
}

// An archived project's agents are stopped, and nothing changes it: its settings
// are gone for Terraform, and a destroy goes on.
func TestAnArchivedProjectsSettingsAreGone(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		id := b.withProjects(t)
		config := b.config(settings("project = \"Security\"\n  instructions = \"Be brief.\""))
		b.test(t, resource.TestCase{Steps: []resource.TestStep{
			{Config: config},
			{
				PreConfig: func() {
					if b.real {
						b.send(t, http.MethodPost, "/v1/projects/"+id+"/archive", "{}")
						return
					}
					v, _ := fakes.Load(b.url)
					v.(*fakeGlen).archived[id] = true
				},
				Config: config, ExpectError: regexp.MustCompile("no project \"Security\""),
			},
		}})
		if _, err := b.api.GetShared(context.Background(), id); !errors.Is(err, tex.ErrArchived) {
			t.Errorf("read an archived project's settings: %v", err)
		}
	})
}

func TestAgentLeavesOut(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.withProjects(t)
		agent := func(text, more string) string {
			return b.config(fmt.Sprintf("resource \"tex_agent\" \"own\" {\n  name = \"own\"\n  instructions = %q\n  model = \"claude-opus-5-5\"\n  %s\n}\n", text, more))
		}
		leaves := func(want ...string) resource.TestCheckFunc {
			return func(*terraform.State) error {
				a, err := b.api.GetAgent(context.Background(), "own")
				if err != nil {
					return err
				}
				var got []string
				if a.Spec.LeavesOut != nil {
					got = slices.Sorted(slices.Values(*a.Spec.LeavesOut))
				}
				if !slices.Equal(got, want) {
					return fmt.Errorf("own leaves out %v, want %v", got, want)
				}
				return nil
			}
		}
		elsewhere := func(names ...string) func() {
			return func() {
				a, err := b.api.GetAgent(context.Background(), "own")
				if err != nil {
					t.Fatal(err)
				}
				a.Spec.LeavesOut = &names
				if _, err := b.api.PutAgent(context.Background(), a.Spec); err != nil {
					t.Fatal(err)
				}
			}
		}
		const both = `leaves_out = ["skills", "instructions"]`
		b.test(t, resource.TestCase{Steps: []resource.TestStep{
			{Config: agent("Work.", `leaves_out = ["tools"]`), ExpectError: regexp.MustCompile(`"tools" is not one of`)},
			{Config: agent("Work.", ""), Check: leaves()},
			{Config: agent("Work.", both), Check: leaves("instructions", "skills")},
			{
				ResourceName: "tex_agent.own", ImportState: true, ImportStateId: "own",
				ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "name",
			},
			{PreConfig: elsewhere("notify"), Config: agent("Work.", both), Check: leaves("instructions", "skills")},
			{Config: agent("Work.", "leaves_out = []"), Check: leaves()},
			// One it does not say is the console's, kept by an apply of something else.
			{PreConfig: elsewhere("notify"), Config: agent("Work.", ""), ConfigPlanChecks: noChange()},
			{Config: agent("Work more.", ""), Check: leaves("notify")},
		}})
	})
}

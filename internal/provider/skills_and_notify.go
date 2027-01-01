package provider

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

// The skill and notify blocks, which an agent and a project's settings both have.

func skillBlock(description string) schema.Block {
	return schema.ListNestedBlock{
		Description: description,
		NestedObject: schema.NestedBlockObject{
			Attributes: map[string]schema.Attribute{
				"name": schema.StringAttribute{
					Description: "The skill's dir name, which its SKILL.md's name must match: at most 64 lowercase letters, digits and hyphens.",
					Required:    true,
				},
				"files": schema.MapAttribute{
					Description: "The skill's text files by path in its dir, SKILL.md among them, usually `{ for f in fileset(\"${path.module}/skills/<name>\", \"**\") : f => file(\"${path.module}/skills/<name>/${f}\") }`.",
					ElementType: types.StringType,
					Optional:    true,
				},
				"files_base64": schema.MapAttribute{
					Description: "The skill's other files by path, each in base64, usually filebase64(\"...\").",
					ElementType: types.StringType,
					Optional:    true,
				},
				"executable": schema.SetAttribute{
					Description: "The paths in files or files_base64 a session may run directly, such as scripts/enrich.sh. Unset, none is executable, and a session runs a script as bash scripts/enrich.sh.",
					ElementType: types.StringType,
					Optional:    true,
				},
			},
		},
	}
}

// slackAttributes are a slack block's channel and the endings posted to it.
func slackAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"channel": schema.StringAttribute{
			Description: "Required in a slack block. The channel's id, such as C0123ABCD (a private channel's starts with G), from the channel's details in Slack. Tex's app must be in the channel.",
			Optional:    true,
		},
		"on": schema.ListAttribute{
			Description: "The endings also posted to the channel, each at most once, with the session's last message and a link to it: finished (a session settled done, with no ask open) and failed (a session failed, not stopped by a budget). Unset or empty, only asks and held calls are posted.",
			ElementType: types.StringType,
			Optional:    true,
			Validators:  []validator.List{eachOnceOf(tex.SlackOn)},
		},
	}
}

func emailBlock() schema.Block {
	return schema.SingleNestedBlock{
		Description: "Email to the org's members.",
		Attributes: map[string]schema.Attribute{
			"to": schema.ListAttribute{
				Description: "Required in an email block. The org members Tex emails, by their sign-in address, usually `tex_member.<name>.email`. Tex refuses the apply if one is not a member of the org, or if on names an event and to names no one.",
				ElementType: types.StringType,
				Optional:    true,
			},
			"on": schema.ListAttribute{
				Description: "What Tex emails them on, each at most once: finished (a session settled done, with no ask open), failed (a session failed, not stopped by a budget) and needs_you (it asked, Tex held one of its calls, or a budget stopped it). Unset or empty, Tex emails them on none.",
				ElementType: types.StringType,
				Optional:    true,
				Validators:  []validator.List{eachOnceOf(tex.NotifyOn)},
			},
		},
	}
}

// checkSkills says what is wrong with the configuration's skill blocks, once
// every skill is known, file() of a path Terraform makes among them.
func checkSkills(ctx context.Context, config tfsdk.Config, diags *diag.Diagnostics) {
	var skillList types.List
	diags.Append(config.GetAttribute(ctx, path.Root("skill"), &skillList)...)
	var skills []skillModel
	if tv, err := skillList.ToTerraformValue(ctx); err == nil && tv.IsFullyKnown() {
		diags.Append(skillList.ElementsAs(ctx, &skills, false)...)
	}
	for i, k := range skills {
		for p := range k.Files {
			if _, both := k.FilesBase64[p]; both {
				diags.AddAttributeError(path.Root("skill").AtListIndex(i).AtName("files_base64"), "Invalid skill",
					fmt.Sprintf("%s is in both files and files_base64; a file is in one.", p))
			}
		}
		for _, p := range k.Executable {
			_, text := k.Files[p]
			_, b64 := k.FilesBase64[p]
			if !text && !b64 {
				diags.AddAttributeError(path.Root("skill").AtListIndex(i).AtName("executable"), "Invalid skill",
					fmt.Sprintf("executable names %s, which is in neither files nor files_base64.", p))
			}
		}
	}
}

// checkNotify says what a notify block lacks. An absent single nested block
// holds its attributes null, so the schema cannot mark one required.
func checkNotify(ctx context.Context, config tfsdk.Config, diags *diag.Diagnostics) {
	var email types.Object
	diags.Append(config.GetAttribute(ctx, path.Root("notify").AtName("email"), &email)...)
	if !email.IsNull() && !email.IsUnknown() {
		if to, ok := email.Attributes()["to"]; ok && to.IsNull() {
			diags.AddAttributeError(path.Root("notify").AtName("email").AtName("to"), "Missing notify.email.to",
				"An email block lists the org members Tex emails in to.")
		}
	}
	var slack types.Object
	diags.Append(config.GetAttribute(ctx, path.Root("notify").AtName("slack"), &slack)...)
	if !slack.IsNull() && !slack.IsUnknown() {
		if channel, ok := slack.Attributes()["channel"]; ok && channel.IsNull() {
			diags.AddAttributeError(path.Root("notify").AtName("slack").AtName("channel"), "Missing notify.slack.channel",
				"A slack block names the channel's id in channel.")
		}
	}
}

// spec is what Tex is sent for m, nil when it says nothing.
func (m *notifyModel) spec() *tex.Notify {
	if m == nil {
		return nil
	}
	n := tex.Notify{}
	if m.Email != nil {
		n.Email = &tex.EmailNotify{To: m.Email.To, On: m.Email.On}
	}
	if m.Slack != nil && !m.Slack.Channel.IsNull() {
		n.Slack = &tex.SlackNotify{Channel: m.Slack.Channel.ValueString(), On: m.Slack.On}
		for name, p := range m.Slack.PostTo {
			if n.Slack.PostTo == nil {
				n.Slack.PostTo = map[string]tex.SlackPostTo{}
			}
			n.Slack.PostTo[name] = tex.SlackPostTo{Channel: p.Channel.ValueString(), About: p.About.ValueString()}
		}
	}
	return &n
}

// canonicalNotify is n as a configuration that says no more than it must
// would read.
func canonicalNotify(n *tex.Notify) *notifyModel {
	if n == nil || n.Email == nil && n.Slack == nil {
		return nil
	}
	m := &notifyModel{}
	if n.Email != nil {
		m.Email = &emailNotifyModel{To: orEmpty(n.Email.To), On: nonEmpty(n.Email.On)}
	}
	if n.Slack != nil {
		m.Slack = &slackNotifyModel{Channel: types.StringValue(n.Slack.Channel), On: nonEmpty(n.Slack.On)}
		for name, p := range n.Slack.PostTo {
			if m.Slack.PostTo == nil {
				m.Slack.PostTo = map[string]slackPostToModel{}
			}
			m.Slack.PostTo[name] = slackPostToModel{Channel: types.StringValue(p.Channel), About: types.StringValue(p.About)}
		}
	}
	return m
}

func skillSpecs(all []skillModel) []tex.AgentSkill {
	var out []tex.AgentSkill
	for _, k := range all {
		skill := tex.AgentSkill{Name: k.Name.ValueString(), Files: map[string]tex.SkillFile{}}
		for p, text := range k.Files {
			skill.Files[p] = tex.SkillFile{Text: &text, Executable: slices.Contains(k.Executable, p)}
		}
		for p, b64 := range k.FilesBase64 {
			skill.Files[p] = tex.SkillFile{Base64: &b64, Executable: slices.Contains(k.Executable, p)}
		}
		out = append(out, skill)
	}
	return out
}

func canonicalSkills(all []tex.AgentSkill) []skillModel {
	var out []skillModel
	for _, k := range all {
		m := skillModel{Name: types.StringValue(k.Name)}
		for p, f := range k.Files {
			if f.Base64 != nil {
				if m.FilesBase64 == nil {
					m.FilesBase64 = map[string]string{}
				}
				m.FilesBase64[p] = *f.Base64
			} else if f.Text != nil {
				if m.Files == nil {
					m.Files = map[string]string{}
				}
				m.Files[p] = *f.Text
			}
			if f.Executable {
				m.Executable = append(m.Executable, p)
			}
		}
		slices.Sort(m.Executable)
		out = append(out, m)
	}
	return out
}

// with is attrs with more beside them.
func with(attrs, more map[string]schema.Attribute) map[string]schema.Attribute {
	maps.Copy(attrs, more)
	return attrs
}

package provider

import (
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

type agentModel struct {
	ID                    types.String   `tfsdk:"id"`
	Name                  types.String   `tfsdk:"name"`
	Instructions          types.String   `tfsdk:"instructions"`
	Model                 types.String   `tfsdk:"model"`
	Harness               types.String   `tfsdk:"harness"`
	Trigger               []triggerModel `tfsdk:"trigger"`
	Tools                 *toolsModel    `tfsdk:"tools"`
	Sandbox               *sandboxModel  `tfsdk:"sandbox"`
	Budget                *budgetModel   `tfsdk:"budget"`
	Queue                 *queueModel    `tfsdk:"queue"`
	KnowledgeBase         types.String   `tfsdk:"knowledge_base"`
	AlsoReads             types.Set      `tfsdk:"also_reads"`
	LeavesOut             types.Set      `tfsdk:"leaves_out"`
	AllowedMessageSenders []string       `tfsdk:"allowed_message_senders"`
	Notify                *notifyModel   `tfsdk:"notify"`
	Skill                 []skillModel   `tfsdk:"skill"`
	Project               types.String   `tfsdk:"project"`
	Version               types.Int64    `tfsdk:"version"`
}

type skillModel struct {
	Name        types.String      `tfsdk:"name"`
	Files       map[string]string `tfsdk:"files"`
	FilesBase64 map[string]string `tfsdk:"files_base64"`
	Executable  []string          `tfsdk:"executable"`
}

type triggerModel struct {
	Schedule     types.String `tfsdk:"schedule"`
	Feed         types.String `tfsdk:"feed"`
	Webhook      types.String `tfsdk:"webhook"`
	Slack        types.String `tfsdk:"slack"`
	Mail         types.String `tfsdk:"mail"`
	Conversation []string     `tfsdk:"conversation"`
}

type toolsModel struct {
	MCP []mcpUseModel `tfsdk:"mcp"`
}

type mcpUseModel struct {
	Server   types.String      `tfsdk:"server"`
	As       types.String      `tfsdk:"as"`
	Policies map[string]string `tfsdk:"policies"`
	Only     []string          `tfsdk:"only"`
}

type sandboxModel struct {
	Image     types.String `tfsdk:"image"`
	Egress    []string     `tfsdk:"egress"`
	WebSearch types.Bool   `tfsdk:"web_search"`
	Web       types.String `tfsdk:"web"`
}

type budgetModel struct {
	TokensPerSession types.Int64   `tfsdk:"tokens_per_session"`
	SessionsPerDay   types.Int64   `tfsdk:"sessions_per_day"`
	MaxTurns         types.Int64   `tfsdk:"max_turns"`
	DollarsPerDay    types.Float64 `tfsdk:"dollars_per_day"`
}

type queueModel struct {
	AtOnce     types.Int64  `tfsdk:"at_once"`
	Attempts   types.Int64  `tfsdk:"attempts"`
	EventsWait types.String `tfsdk:"events_wait"`
}

type notifyModel struct {
	Email *emailNotifyModel `tfsdk:"email"`
	Slack *slackNotifyModel `tfsdk:"slack"`
}

type slackNotifyModel struct {
	Channel types.String                `tfsdk:"channel"`
	On      []string                    `tfsdk:"on"`
	PostTo  map[string]slackPostToModel `tfsdk:"post_to"`
}

type slackPostToModel struct {
	Channel types.String `tfsdk:"channel"`
	About   types.String `tfsdk:"about"`
}

type emailNotifyModel struct {
	To []string `tfsdk:"to"`
	On []string `tfsdk:"on"`
}

// spec is the agent JSON m says. A harness or project that is unset, or
// unknown until Tex answers, is left out, and Tex picks it.
func (m agentModel) spec() tex.AgentSpec {
	s := tex.AgentSpec{
		Agent:                 m.Name.ValueString(),
		Instructions:          m.Instructions.ValueString(),
		Harness:               m.Harness.ValueString(),
		Model:                 m.Model.ValueString(),
		KnowledgeBase:         m.KnowledgeBase.ValueStringPointer(),
		AlsoReads:             namesIn(m.AlsoReads),
		LeavesOut:             namesIn(m.LeavesOut),
		AllowedMessageSenders: m.AllowedMessageSenders,
		Project:               m.Project.ValueString(),
	}
	for _, t := range m.Trigger {
		s.Trigger = append(s.Trigger, tex.Trigger{
			Schedule:     t.Schedule.ValueStringPointer(),
			Feed:         t.Feed.ValueStringPointer(),
			Webhook:      t.Webhook.ValueStringPointer(),
			Slack:        t.Slack.ValueStringPointer(),
			Mail:         t.Mail.ValueStringPointer(),
			Conversation: t.Conversation,
		})
	}
	if m.Tools != nil {
		for _, u := range m.Tools.MCP {
			s.Tools.MCP = append(s.Tools.MCP, tex.McpUse{Server: u.Server.ValueString(), As: u.As.ValueString(), Policies: u.Policies, Only: u.Only})
		}
	}
	if m.Sandbox != nil {
		s.Sandbox = tex.Sandbox{Image: m.Sandbox.Image.ValueStringPointer(), Egress: m.Sandbox.Egress, WebSearch: m.Sandbox.WebSearch.ValueBool(), Web: m.Sandbox.Web.ValueString()}
	}
	if m.Budget != nil {
		s.Budget = tex.Budget{
			TokensPerSession: m.Budget.TokensPerSession.ValueInt64Pointer(),
			SessionsPerDay:   m.Budget.SessionsPerDay.ValueInt64Pointer(),
			MaxTurns:         m.Budget.MaxTurns.ValueInt64Pointer(),
			DollarsPerDay:    m.Budget.DollarsPerDay.ValueFloat64Pointer(),
		}
	}
	if q := m.Queue; q != nil && !(q.AtOnce.IsNull() && q.Attempts.IsNull() && q.EventsWait.IsNull()) {
		s.Queue = &tex.Queue{AtOnce: q.AtOnce.ValueInt64Pointer(), Attempts: q.Attempts.ValueInt64Pointer(), EventsWait: q.EventsWait.ValueStringPointer()}
	}
	s.Notify, s.Skills = m.Notify.spec(), skillSpecs(m.Skill)
	return s.Normalized()
}

// canonicalModel is a as a configuration that says no more than it must
// would read: empty lists, web search off and empty blocks are unset.
func canonicalModel(a tex.Agent) agentModel {
	s := a.Spec
	m := agentModel{
		Name:                  types.StringValue(s.Agent),
		Instructions:          types.StringValue(s.Instructions),
		Model:                 types.StringValue(s.Model),
		Harness:               types.StringValue(s.Harness),
		KnowledgeBase:         types.StringPointerValue(s.KnowledgeBase),
		AlsoReads:             namesSet(s.AlsoReads),
		LeavesOut:             namesSet(s.LeavesOut),
		AllowedMessageSenders: nonEmpty(s.AllowedMessageSenders),
		Project:               projectOf(s),
		Version:               types.Int64Value(a.Version),
	}
	for _, t := range s.Trigger {
		m.Trigger = append(m.Trigger, triggerModel{
			Schedule:     types.StringPointerValue(t.Schedule),
			Feed:         types.StringPointerValue(t.Feed),
			Webhook:      types.StringPointerValue(t.Webhook),
			Slack:        types.StringPointerValue(t.Slack),
			Mail:         types.StringPointerValue(t.Mail),
			Conversation: nonEmpty(t.Conversation),
		})
	}
	if len(s.Tools.MCP) > 0 {
		m.Tools = &toolsModel{}
		for _, u := range s.Tools.MCP {
			as := types.StringNull()
			if u.As != "" {
				as = types.StringValue(u.As)
			}
			m.Tools.MCP = append(m.Tools.MCP, mcpUseModel{Server: types.StringValue(u.Server), As: as, Policies: u.Policies, Only: u.Only})
		}
	}
	if sb := s.Sandbox; sb.Image != nil || len(sb.Egress) > 0 || sb.WebSearch || sb.Web != "" {
		m.Sandbox = &sandboxModel{Image: types.StringPointerValue(sb.Image), Egress: nonEmpty(sb.Egress), WebSearch: types.BoolNull(), Web: types.StringNull()}
		if sb.Web != "" {
			m.Sandbox.Web = types.StringValue(sb.Web)
		}
		if sb.WebSearch {
			m.Sandbox.WebSearch = types.BoolValue(true)
		}
	}
	if b := s.Budget; b.TokensPerSession != nil || b.SessionsPerDay != nil || b.MaxTurns != nil || b.DollarsPerDay != nil {
		m.Budget = &budgetModel{
			TokensPerSession: types.Int64PointerValue(b.TokensPerSession),
			SessionsPerDay:   types.Int64PointerValue(b.SessionsPerDay),
			MaxTurns:         types.Int64PointerValue(b.MaxTurns),
			DollarsPerDay:    types.Float64PointerValue(b.DollarsPerDay),
		}
	}
	if q := s.Queue; q != nil {
		m.Queue = &queueModel{AtOnce: types.Int64PointerValue(q.AtOnce), Attempts: types.Int64PointerValue(q.Attempts), EventsWait: types.StringPointerValue(q.EventsWait)}
	}
	m.Notify, m.Skill = canonicalNotify(s.Notify), canonicalSkills(s.Skills)
	return m
}

// projectOf is the project Tex answered, null for General, which it leaves
// out.
func projectOf(s tex.AgentSpec) types.String {
	if s.Project == "" {
		return types.StringNull()
	}
	return types.StringValue(s.Project)
}

// namesIn is the names in set, or nil when it is unset or unknown, which
// leaves what Tex has as it is.
func namesIn(set types.Set) *[]string {
	if set.IsNull() || set.IsUnknown() {
		return nil
	}
	names := []string{}
	for _, v := range set.Elements() {
		if s, ok := v.(types.String); ok {
			names = append(names, s.ValueString())
		}
	}
	slices.Sort(names)
	return &names
}

// namesSet is the names Tex answers, which may leave out an empty list.
func namesSet(names *[]string) types.Set {
	values := []attr.Value{}
	if names != nil {
		for _, n := range *names {
			values = append(values, types.StringValue(n))
		}
	}
	return types.SetValueMust(types.StringType, values)
}

// refreshed keeps m, as written, while Tex holds the spec it says. The
// project is compared apart (agentResource.project), so that one made again
// elsewhere changes nothing else. What the agent also reads and what it
// leaves out are read on their own, as they may change outside a configuration
// that does not say them.
func (m agentModel) refreshed(a tex.Agent) agentModel {
	was, is := m.spec(), a.Spec
	was.Project, is.Project = "", ""
	was.AlsoReads, is.AlsoReads = nil, nil
	was.LeavesOut, is.LeavesOut = nil, nil
	if was.Equal(is) {
		m.Project = projectOf(a.Spec)
		m.Version = types.Int64Value(a.Version)
		m.AlsoReads, m.LeavesOut = namesSet(a.Spec.AlsoReads), namesSet(a.Spec.LeavesOut)
		return m
	}
	now := canonicalModel(a)
	now.ID = m.ID
	return now
}

func orEmpty(xs []string) []string {
	if xs == nil {
		return []string{}
	}
	return xs
}

func nonEmpty(xs []string) []string {
	if len(xs) == 0 {
		return nil
	}
	return xs
}

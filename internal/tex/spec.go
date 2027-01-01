package tex

import (
	"encoding/json"
	"reflect"
	"strings"
)

type AgentSpec struct {
	Agent        string `json:"agent"`
	Instructions string `json:"instructions"`
	// Harness is left out when empty, and Tex picks it.
	Harness string    `json:"harness,omitempty"`
	Model   string    `json:"model"`
	Trigger []Trigger `json:"trigger"`
	Tools   Tools     `json:"tools"`
	Sandbox Sandbox   `json:"sandbox"`
	Budget  Budget    `json:"budget"`
	// Queue is left out when it says nothing, as Tex writes it.
	Queue         *Queue  `json:"queue,omitempty"`
	KnowledgeBase *string `json:"knowledge_base"`
	// AlsoReads are the knowledge bases the agent only reads. Nil leaves
	// them out, and Tex keeps the ones it has; empty is none.
	AlsoReads *[]string `json:"also_reads,omitempty"`
	// LeavesOut are the settings of its project the agent does without: see
	// SharedSettings. Nil leaves them out, and Tex keeps what it has; empty
	// is none.
	LeavesOut *[]string `json:"leaves_out,omitempty"`
	// AllowedMessageSenders are the roles whose members may message the
	// agent, allowing its held calls among those messages, besides its
	// admins. Left out when none, as Tex writes it.
	AllowedMessageSenders []string `json:"allowed_message_senders,omitempty"`
	// Notify is who Tex emails when the agent's session finishes, fails
	// or needs someone, and the Slack channel its asks and held calls are
	// posted to. Left out when unset, as Tex writes it.
	Notify *Notify `json:"notify,omitempty"`
	// Skills are mounted read-only into the agent's sessions, each a
	// SKILL.md and the files beside it. Left out when none, as Tex
	// writes it.
	Skills []AgentSkill `json:"skills,omitempty"`
	// Project is the project the agent is in, by name or id. Sent empty, a
	// new agent is in General and any other stays where it is. Tex answers
	// its name, and none for General.
	Project string `json:"project,omitempty"`
}

// AgentSkill is one of an agent's skills: its files by path in the
// skill's dir, SKILL.md among them.
type AgentSkill struct {
	Name  string               `json:"name"`
	Files map[string]SkillFile `json:"files"`
}

// SkillFile is a file's text, or its bytes in base64, and whether it is
// executable. Tex writes a text file that is not executable as a bare
// string and every other one as an object.
type SkillFile struct {
	Text       *string
	Base64     *string
	Executable bool
}

type skillFileObject struct {
	Text       *string `json:"text,omitempty"`
	Base64     *string `json:"base64,omitempty"`
	Executable bool    `json:"executable,omitempty"`
}

func (f SkillFile) MarshalJSON() ([]byte, error) {
	if f.Text != nil && f.Base64 == nil && !f.Executable {
		return json.Marshal(*f.Text)
	}
	return json.Marshal(skillFileObject(f))
}

func (f *SkillFile) UnmarshalJSON(b []byte) error {
	var text string
	if err := json.Unmarshal(b, &text); err == nil {
		*f = SkillFile{Text: &text}
		return nil
	}
	var o skillFileObject
	if err := json.Unmarshal(b, &o); err != nil {
		return err
	}
	*f = SkillFile(o)
	return nil
}

type Notify struct {
	Email *EmailNotify `json:"email,omitempty"`
	Slack *SlackNotify `json:"slack,omitempty"`
}

// SlackNotify posts each of the agent's asks and held calls to Channel,
// a Slack channel's id, in the workspace the org added Tex's Slack app to,
// and each session's ending On names, with its last message: finished,
// failed. Tex leaves On out when empty.
type SlackNotify struct {
	Channel string                 `json:"channel"`
	On      []string               `json:"on,omitempty"`
	PostTo  map[string]SlackPostTo `json:"post_to,omitempty"`
}

// SlackPostTo is a channel the agent may post to at any time with Tex's
// slack_post tool, under the name it is listed by, and what it is for.
type SlackPostTo struct {
	Channel string `json:"channel"`
	About   string `json:"about"`
}

// EmailNotify emails the org's members To, by their sign-in address, on
// each of the events On: finished, failed and needs_you.
type EmailNotify struct {
	To []string `json:"to"`
	On []string `json:"on"`
}

// NotifyOn is every event an agent's notify may name.
var NotifyOn = []string{"finished", "failed", "needs_you"}

// SlackOn is every ending an agent's notify.slack.on may name: its asks
// and held calls are posted whatever it says.
var SlackOn = []string{"finished", "failed"}

type Trigger struct {
	Schedule *string `json:"schedule,omitempty"`
	Feed     *string `json:"feed,omitempty"`
	Webhook  *string `json:"webhook,omitempty"`
	Slack    *string `json:"slack,omitempty"`
	Mail     *string `json:"mail,omitempty"`
	// Conversation is a webhook trigger's conversation key: JSON Pointers
	// into the delivery's body. Deliveries whose values match join one
	// session.
	Conversation []string `json:"conversation,omitempty"`
}

type Tools struct {
	MCP []McpUse `json:"mcp"`
}

type Sandbox struct {
	Image  *string  `json:"image"`
	Egress []string `json:"egress"`
	// WebSearch is left out when off, as Tex writes it.
	WebSearch bool `json:"web_search,omitempty"`
	// Web is "allowlist" or "open", left out when allowlist, as Tex writes it.
	Web string `json:"web,omitempty"`
}

type Budget struct {
	TokensPerSession *int64 `json:"tokens_per_session"`
	SessionsPerDay   *int64 `json:"sessions_per_day"`
	MaxTurns         *int64 `json:"max_turns"`
	// DollarsPerDay is left out when unset, as Tex writes it.
	DollarsPerDay *float64 `json:"dollars_per_day,omitempty"`
}

// Queue is how the agent's tasks run: how many at once, how many times one
// is tried when its run breaks after the model answered, and how long a
// webhook's event waits, such as 24h.
type Queue struct {
	AtOnce     *int64  `json:"at_once,omitempty"`
	Attempts   *int64  `json:"attempts,omitempty"`
	EventsWait *string `json:"events_wait,omitempty"`
}

type Agent struct {
	Version int64     `json:"version"`
	Spec    AgentSpec `json:"spec"`
	// Warnings are what Tex says of a save it made.
	Warnings []string `json:"warnings,omitempty"`
}

// General is the id of the project every org starts with.
const General = "general"

// Project is one of the org's projects. An org has none while its captains
// are off.
type Project struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type KnowledgeBaseSpec struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Guidance    *string `json:"guidance"`
	Curator     Curator `json:"curator"`
}

type Curator struct {
	Model string `json:"model"`
	// Each limit is left out when unset, as Tex writes it.
	TokensPerDay  *int64 `json:"tokens_per_day,omitempty"`
	TokensPerTurn *int64 `json:"tokens_per_turn,omitempty"`
}

type KnowledgeBase struct {
	Version int64             `json:"version"`
	Spec    KnowledgeBaseSpec `json:"spec"`
}

func (s AgentSpec) Normalized() AgentSpec {
	s.Trigger = orEmpty(s.Trigger)
	s.Tools.MCP = normalizedUses(s.Tools.MCP)
	s.Sandbox.Egress = orEmpty(s.Sandbox.Egress)
	if len(s.AllowedMessageSenders) == 0 {
		s.AllowedMessageSenders = nil
	}
	if len(s.Skills) == 0 {
		s.Skills = nil
	}
	// A notify with no email and no Slack says nothing, and Tex leaves
	// it out.
	if s.Notify != nil && s.Notify.Email == nil && s.Notify.Slack == nil {
		s.Notify = nil
	}
	if s.Notify != nil {
		n := s.Notify.normalized()
		s.Notify = &n
	}
	return s
}

func (n Notify) normalized() Notify {
	out := Notify{}
	if n.Slack != nil {
		sl := *n.Slack
		if len(sl.On) == 0 {
			sl.On = nil
		}
		if len(sl.PostTo) == 0 {
			sl.PostTo = nil
		}
		out.Slack = &sl
	}
	if n.Email != nil {
		e := *n.Email
		e.To, e.On = orEmpty(e.To), orEmpty(e.On)
		out.Email = &e
	}
	return out
}

// Equal is whether n and o say the same, however an address is written.
func (n Notify) Equal(o Notify) bool {
	return reflect.DeepEqual(n.normalized().foldedAddresses(), o.normalized().foldedAddresses())
}

// Equal is whether s and o say the same agent. Tex matches
// notify.email.to to the org's members whatever the case, and keeps
// each as the member's own address.
func (s AgentSpec) Equal(o AgentSpec) bool {
	return reflect.DeepEqual(s.Normalized().foldedAddresses(), o.Normalized().foldedAddresses())
}

func (s AgentSpec) foldedAddresses() AgentSpec {
	if s.Notify != nil {
		n := s.Notify.foldedAddresses()
		s.Notify = &n
	}
	return s
}

func (n Notify) foldedAddresses() Notify {
	if n.Email == nil {
		return n
	}
	e := *n.Email
	e.To = make([]string, len(n.Email.To))
	for i, to := range n.Email.To {
		e.To[i] = strings.ToLower(to)
	}
	return Notify{Email: &e, Slack: n.Slack}
}

func orEmpty[T any](xs []T) []T {
	if xs == nil {
		return []T{}
	}
	return xs
}

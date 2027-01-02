# Terraform provider for Tex

[Tex](https://trytex.ai) runs teams of background agents for your org
and turns every run into knowledge. This provider keeps your Tex org as
code: each agent is a `tex_agent`, each knowledge base a
`tex_knowledge_base`, each feed its agents start on a `tex_feed`, each
of the org's tools a `tex_tool`, each of its
people a `tex_member`, each of its own roles a `tex_role`, each policy
on a tool's function a `tex_tool_policy`, the org's model keys
`tex_model_key`, whether OpenRouter's hosts may keep its data
`tex_openrouter_kept_data`, its webhooks' secrets `tex_github_webhook_secret`,
`tex_stripe_webhook_secret` and `tex_signed_webhook_secret`, its
auto refill `tex_auto_refill`, the GitHub repositories a project uses
`tex_project_repositories`, what a project gives every agent in it
`tex_project_settings`, and each other thing a project or a role is given
`tex_project_knowledge_base`, `tex_role_tool` and the like.
`terraform plan` shows what would change, and `terraform apply` changes
it through Tex's admin API.

## Requirements

- Terraform 1.11 or later. The write-only `credential_wo` and `key_wo`
  arguments need it.
- A personal API token of a Tex admin. Sign in to the console as a
  member with the `admin` role, open Org settings, and make one under API
  tokens. Tex shows it once. The provider acts as that admin, so Tex
  records each change under their email. The token stops working when
  they revoke it or are no longer an admin.

## Install and configure

```hcl
terraform {
  required_providers {
    tex = {
      source  = "try-tex-ai/tex"
      version = "~> 0.11"
    }
  }
}

provider "tex" {
  url = "https://app.trytex.ai"
  # api_key comes from TEX_API_KEY, kept out of the file.
}
```

Run `terraform init` to install the provider from the Terraform registry.

| Setting | Environment variable | Notes |
|---|---|---|
| `url` | `TEX_URL`, or `GLEN_URL` | Tex's API, as the console's Org settings show it under API and Terraform. |
| `api_key` | `TEX_API_KEY`, or `GLEN_API_KEY` | An admin's personal API token, `texpat_...`. Sensitive. |

Terraform does not save provider settings in state, so the token can come
from an ephemeral value, such as a secret manager's:

```hcl
ephemeral "aws_secretsmanager_secret_version" "tex_token" {
  secret_id = "tex/terraform-token"
}

provider "tex" {
  url     = "https://app.trytex.ai"
  api_key = ephemeral.aws_secretsmanager_secret_version.tex_token.secret_string
}
```

Agents also reach Tex through its API and the console's forms. The
provider marks every write it makes as Terraform's, and the console warns
before an edit that the next apply would undo. Each agent's and knowledge
base's page in the console shows its resource, ready to copy.

## Define an agent

```hcl
resource "tex_agent" "alert_triage" {
  name         = "alert-triage"
  instructions = file("${path.module}/alert-triage.md")
  model        = "claude-opus-5-5"

  trigger {
    schedule = "0 */6 * * *"
  }

  sandbox {
    egress     = ["api.github.com", "*.githubusercontent.com"]
    web_search = true
    web        = "open"
  }

  budget {
    sessions_per_day = 200
  }

  notify {
    email {
      to = ["ann@example.com"]
      on = ["failed", "needs_you"]
    }
  }
}
```

| Argument | Notes |
|---|---|
| `name` | Required. Kebab-case. Changing it replaces the agent. |
| `instructions` | Required. The text, not a path; use `file()`. |
| `model` | Required. |
| `harness` | Optional, and best left unset: the model decides it. Tex picks it and the attribute holds Tex's choice: `claude-code` for a Claude model, `codex` for an OpenAI model, and for any other maker's the one Tex runs it on. If Tex moves an agent to another harness, an unset `harness` plans no change, and a pinned one that Tex no longer picks is refused. |
| `trigger` | Repeated block. Each sets exactly one of `schedule` (five-field cron, UTC), `feed` (a feed's name, usually `tex_feed.<name>.name`, or one the deployment polls) `webhook` (`<source>:<event>`: `github:pull_request`, `stripe:invoice.payment_failed`, or `hook:<event>` for the signed webhook), `slack` (a Slack channel's id, such as `C0123ABCD`: a message there that mentions Tex's bot, at the top or in a thread, starts a session, which answers in that thread; Tex's Slack app must be added to the org and its bot invited to the channel) and `mail` (who may start the agent by mail to its own address, `<agent>.<project>.<org>@` the deployment's agents' domain (an agent from before Tex named agents inside their project keeps `<agent>.<org>@`): `*` for anyone, `@example.com` for a domain, or one address; a domain or an address counts only when the mail passes DMARC, and each reply in a mail's thread joins its session). Messages need no trigger: anyone who has the agent's project can message it with their own token. A `webhook` trigger may also set `conversation`, up to 4 JSON Pointers into the delivery's body, such as `["/repository/id", "/issue/number"]`: a delivery whose values match an open conversation's joins its session instead of starting one, and the conversation moves to a new session once that one has used its turn or token budget or was stopped. |
| `tools` | Block. `mcp`: the tools the agent uses, a list of `{ server, as, policies, only }`, where `server` is a tool's name, usually `tex_tool.<name>.name`, `as` is `agent`, the account connected for the agent's project on the tool's page, or `service` (unset), the tool's own credential, and `policies` holds back the tool's functions for this agent, by function name: `approve` (a call waits for a person's approval in its session) or `never` (Tex refuses it). A function gets the stricter of the agent's policy and the org's, which admins set with `tex_tool_policy` or on the tool's page in the console, so an agent makes one stricter, never looser. `only` names the only functions of the tool this agent may call. Tex refuses a policy while a CLI tool of the same service that the agent has sends every request with its credential. See [Define a tool](#define-a-tool). |
| `sandbox` | Block. `image`: a container image for the sandbox. `egress`: the hosts the sandbox may connect to, besides Tex: a hostname such as `api.github.com`, or `*.` and a domain such as `*.githubusercontent.com`; unset, it reaches Tex only. `web_search`: the model provider's server-side web search, which runs at the provider, past the egress list; off when unset. `web`: `allowlist` or `open`; `open` adds Tex's web_fetch tool, which fetches outside the sandbox only URLs the session has already seen; `allowlist` when unset. |
| `budget` | Block. `tokens_per_session`, `sessions_per_day`, `max_turns` (the turns a session takes before a person gives it more, and the model steps one turn may take; unset, a session has no turn limit and one turn takes at most 200 steps; Codex has no limit on steps) and `dollars_per_day` (what the agent's sessions of the last 24 hours may cost before its next tasks wait). |
| `queue` | Block. `at_once`: how many of the agent's tasks run at once. `attempts`: how many times a task is tried when its run breaks after the model has answered; once when unset. `events_wait`: how long a webhook's event waits before Tex drops it, such as `12h`; 24h when unset. |
| `notify` | Block. `email`, a block: `to`, required, the org members Tex emails, by their sign-in address, usually `tex_member.<name>.email`; and `on`, what it emails them on, each at most once: `finished` (a session settled done, with no ask open), `failed` (a session failed, not stopped by a budget) and `needs_you` (it asked, Tex held one of its calls, or a budget stopped it). Unset, Tex emails no one. Tex refuses an address that is not a member's. `slack`, a block: `channel`, required, the id of the channel its questions and held calls are posted to; `on`, `finished` and `failed`, to post those too; and `post_to`, up to 20 channels the agent may post to itself, each `{ channel, about }`. |
| `knowledge_base` | The agent's main knowledge base, which it reads and which learns from its runs, usually `tex_knowledge_base.<name>.name`. |
| `also_reads` | Up to eight other knowledge bases the agent reads and never writes. What it learns from one can end up in its `knowledge_base`, which it needs to have. Unset, Tex keeps the ones the agent has, such as those picked in the console; an empty list is none. |
| `leaves_out` | What the agent does without of the settings its project gives every agent (`tex_project_settings`): `instructions`, `notify` and `skills`. Unset, Tex keeps what the agent leaves out, such as what was picked in the console; an empty set is nothing. |
| `project` | Optional. The project the agent is in, by its name in Tex or its id. Unset, a new agent is in General, and the attribute holds the project the agent is in, or nothing for General. An agent stays in the project it was made in: Tex refuses a plan that names another. Agents give each other work only within a project. Tex refuses the apply if the org has no such project, or if the project does not have a tool or a knowledge base the agent uses. |
| `skill` | Repeated block. A skill the agent's sessions can load: `name`, the skill's dir name; `files`, its text files by path, `SKILL.md` among them; `files_base64`, its other files; and `executable`, the paths a session may run directly. See [Give an agent skills](#give-an-agent-skills). |
| `version` | Computed. The agent's version in Tex. |
| `id` | Computed. What names this agent and no other in the org, for a resource such as `tex_tool_policy`: its project's id, a full stop and its name, or its name alone for one made before Tex named agents inside their project. |

`terraform plan` asks Tex to check each changed agent, so plan fails on
an agent Tex would refuse at apply, with Tex's message. A value that is
unknown until apply, such as an image from a repository made in the same
apply, skips that check, and Tex checks the agent at apply instead.

Each refresh reads the agent back from Tex. An agent changed some other
way shows as a change in the next plan, and an agent deleted in Tex shows
as one to create.

Two projects may each have an agent of one name. Write the name alone in `name`
and the project in `project`: a `name` that holds a project, such as
`security/alert-triage`, is refused.

**If 0.9 or earlier applied a `name` that held a project,** its state may now hold
General's agent of that name, and taking the block out would delete that agent.
Before you apply with this version, take the block's agent out of the state with
`terraform state rm`, write its `name` and `project` apart, and import it as below.

To manage an agent that already exists in Tex, import it by its name in
General, by its project and name, or by its `id`:

```sh
terraform import tex_agent.alert_triage alert-triage
terraform import tex_agent.alert_triage Security/alert-triage
```

Creating an agent whose name Tex already has fails and asks you to import
it, so two configurations never overwrite each other's agent.

## Give an agent skills

A skill is a dir with a `SKILL.md`, whose frontmatter names it and says
when to use it, and any files beside it. Each session lists every skill
by name and description and reads one in full when it uses it. Skills are
mounted read-only, and change only with the agent, as a new version.

```text
skills/
  digest-format/
    SKILL.md
  tally/
    SKILL.md
    tally.py
```

```hcl
locals {
  skills = ["digest-format", "tally"]
}

resource "tex_agent" "competitor_watch" {
  # name, instructions, model, as above

  dynamic "skill" {
    for_each = local.skills
    content {
      name = skill.value
      files = {
        for f in fileset("${path.module}/skills/${skill.value}", "**") :
        f => file("${path.module}/skills/${skill.value}/${f}")
      }
    }
  }
}
```

A skill may be only Markdown, or carry scripts. The sandbox has bash and
Python 3 with its standard library. A `SKILL.md` that says to run
`python3 tally.py` needs nothing more; list a script in `executable` to
let a session run it directly as `./tally.py`. A binary file goes in
`files_base64` with `filebase64()`.

Tex refuses frontmatter keys it does not know, more than 20 skills, more
than 50 files in one skill and more than 1 MiB in all, and `terraform
plan` shows Tex's message.

## Define a knowledge base

A knowledge base is the files that the agents which name it read, at
`/knowledge_base` in their sandboxes. Each knowledge base has one curator,
which Tex runs. The curator writes it, and people can edit its pages.

```hcl
resource "tex_knowledge_base" "secops" {
  name        = "secops"
  description = "What the security operations agents know about our hosts, alerts and people."
  guidance    = file("${path.module}/secops-knowledge-base.md")

  curator {
    model          = "claude-opus-5-5"
    tokens_per_day = 2000000
  }
}

resource "tex_agent" "alert_triage" {
  name           = "alert-triage"
  knowledge_base = tex_knowledge_base.secops.name
  # instructions, model, triggers, tools, as above
}
```

| Argument | Notes |
|---|---|
| `name` | Required. Kebab-case. Changing it replaces the knowledge base. Knowledge base names and agent names are separate. |
| `description` | Required, not blank. What the knowledge base is for. The console shows it and the curator reads it. |
| `guidance` | Optional. Your team's direction to the curator, such as "one page per host group". |
| `curator` | Required block. `model`, and two optional limits, `tokens_per_day` (at least 1) and `tokens_per_turn` (at least 200,000). Left out, the curator has no such limit. A limit counts cache reads at a tenth of their tokens. |
| `seed` | Optional. Starting pages, Markdown by path. See [Seed a knowledge base](#seed-a-knowledge-base). |
| `version` | Computed. The knowledge base's version in Tex. |

A new knowledge base starts with an empty `index.md`. Plan, refresh and import work as for
agents: `terraform import tex_knowledge_base.secops secops`.

At plan, Tex checks only that an agent's `knowledge_base` and `also_reads`
are knowledge base names, so the first plan of a new knowledge base and its agents works.
At apply, Tex refuses an agent whose knowledge base does not exist.
Terraform creates the knowledge base before the agents that reference it.

Tex refuses to delete a knowledge base while any agent names it, and the
apply fails with Tex's message naming those agents. `terraform destroy`
deletes the agents first, because they reference the knowledge base. An
agent that names the knowledge base as a plain string, or one made outside
this configuration, has no such reference, so change or delete it first.
To delete one that an agent also reads, first apply an `also_reads` without
it (`[]` for none), then remove the knowledge base in a second apply.

### Seed a knowledge base

`seed` gives a knowledge base starting pages that its curator then owns.

```hcl
resource "tex_knowledge_base" "market" {
  # name, description, curator, as above

  seed = {
    for f in fileset("${path.module}/knowledge", "**/*.md") :
    f => file("${path.module}/knowledge/${f}")
  }
}
```

Tex writes the seed's pages in one revision in your name and tells the
curator. On each later apply that changes the seed, for each page:

- missing, or empty, and never seeded: Tex writes it;
- still the text a seed last wrote: Tex updates it;
- changed by the curator or a person, or written before any seed: Tex
  leaves it, and the apply warns;
- deleted or moved since a seed wrote it: Tex leaves it gone, and the
  apply warns.

A page dropped from the seed stays in the knowledge base. The state holds
the seed as you configured it, so the curator's edits never show as a
change, and removing `seed` deletes no page. Only an admin's token can
seed, as for the rest of the knowledge base.

## Define a feed

A feed is a document Tex polls for the org: an RSS feed, an OSV list or
CISA's known-exploited list. Each new entry is a message to every agent
whose trigger names the feed.

```hcl
resource "tex_feed" "zero_wire" {
  name     = "zero-wire"
  format   = "rss"
  url      = "https://radar.cloudflare.com/zero-wire/feed"
  baseline = false
}

resource "tex_agent" "intel" {
  name = "intel"
  trigger {
    feed = tex_feed.zero_wire.name
  }
  # instructions, model, tools, as above
}
```

| Argument | Notes |
|---|---|
| `name` | Required. Kebab-case. Changing it replaces the feed. It may not be a feed the deployment already polls. |
| `format` | Required. `rss` (an entry per item, keyed by its guid), `osv` (a JSON array of OSV records) or `cisa-kev`. |
| `url` | Required. https on a public address. Tex follows no redirect, so give the address the feed answers at. |
| `poll_secs` | Optional. Seconds between polls, 60 to 86400. Defaults to 3600. |
| `baseline` | Optional. Defaults to true: what the feed lists at its first poll is marked seen, so an old list does not start a session per entry. Set false to send every entry already listed. |
| `version` | Computed. The feed's version in Tex. |

Until an agent starts on a feed, Tex takes only its baseline and checks
every minute for one, so an agent created after its feed starts on it
within a minute. Tex
refuses to delete a feed while an agent's trigger names it. Terraform
destroys the agents first when their triggers reference
`tex_feed.<name>.name`; an agent that names the feed as a plain string,
or one made outside this configuration, still blocks the delete. Renaming
a feed replaces it, and the old one is deleted before the agents move to
the new name unless the feed sets `lifecycle { create_before_destroy =
true }`. Import works as for agents:
`terraform import tex_feed.zero_wire zero-wire`.

## Define a tool

A tool is something the org's agents use: an MCP server at a `url`, a
`sample` Tex answers itself, one of Tex's own tools (`builtin`), or a
service the agents' CLIs call (`cli`).
The console shows the org's tools under Tools. An agent names a tool in
`tools.mcp`:

```hcl
resource "tex_tool" "tickets" {
  name = "tickets"
  url  = "https://tickets.example.com/mcp"
}

resource "tex_tool" "notion" {
  name = "notion"
  url  = "https://mcp.notion.com/mcp"

  # People and agents sign in to it in the console. Tex finds the
  # server's sign-in and registers itself there when the tool is created.
  connect {}
}

resource "tex_tool" "datadog" {
  name = "datadog"
  url  = "https://mcp.datadoghq.com/mcp"

  # Tex adds the key to every call an agent makes as the service.
  credential {
    kind   = "api-key"
    header = "DD-API-KEY"
  }
  credential_wo         = var.datadog_api_key # an ephemeral variable
  credential_wo_version = 1
}

resource "tex_tool" "github" {
  name = "github"

  cli {
    hosts = [
      { host = "api.github.com" },
      { host = "github.com", auth = "basic", user = "x-access-token" },
    ]
    allow = ["*.githubusercontent.com"]
    env   = { GH_TOKEN = "glen-proxy-injected" }
  }

  connect {
    provider = "github-oauth"
    scopes   = ["repo"]
  }
}

# The same service, read-only and one repository: the proxy sends only
# these requests with the token. On github.com it refuses the rest, a push
# included; on api.github.com it sends the rest with no token, so public
# reads still work.
resource "tex_tool" "app_source" {
  name = "app-source"

  cli {
    hosts = [
      { host = "api.github.com", others = "anonymous", requests = [
        { method = "GET", path = "/repos/acme/app" },
        { method = "GET", path = "/repos/acme/app/contents/**" },
        { method = "GET", path = "/repos/acme/app/commits/**" },
      ] },
      { host = "github.com", auth = "basic", user = "x-access-token", requests = [
        { method = "GET", path = "/acme/app.git/info/refs" },
        { method = "POST", path = "/acme/app.git/git-upload-pack" },
      ] },
    ]
    allow = ["*.githubusercontent.com", "codeload.github.com"]
    env   = { GH_TOKEN = "glen-proxy-injected" }
  }

  connect {
    provider = "github-oauth"
    scopes   = ["repo"]
  }
}

resource "tex_agent" "alert_triage" {
  name = "alert-triage"
  # instructions, model, triggers, as above

  tools {
    mcp = [
      { server = tex_tool.tickets.name },
      { server = tex_tool.datadog.name },
      { server = tex_tool.notion.name, as = "agent" },
      { server = tex_tool.github.name, as = "agent" },
    ]
  }
}
```

| Argument | Notes |
|---|---|
| `name` | Required. Kebab-case, not `tex` or `glen`. Changing it replaces the tool. Tool names and agent names are separate. |
| `description` | What the tool is for, in one line of at most 300 characters. The console shows it beside the tool, and Tex reads it when it helps write an agent. |
| `url` | Where the MCP server answers, http or https. Set exactly one of `url`, `sample`, `builtin` and `cli`. |
| `sample` | A sample MCP server Tex answers itself: `meetings` or `incident`. |
| `builtin` | One of Tex's own tools: `mail`, whose `send_mail` sends from each agent's own address and starts held for a person's Allow. |
| `cli` | Block. A service the agents' CLIs call. Tex adds the connection's token to requests to its `hosts` outside the sandbox, so the token never enters it. `hosts` is a list of `{ host, auth, user, requests, others }`: `host` is one lowercase hostname, and `auth` is how the token is written, `bearer` (unset) or `basic` with `user` as the user. `requests`, when set, are the only requests the proxy sends on the host with the token, each `{ method, path }`. With `others` unset or `refuse`, any other gets Tex's 403, never reaches the service and is on the session refused; with `others = "anonymous"` it goes with no token at all. In a `path`, `*` matches within one segment and a final `**` the rest of the path. Paths compare without case, and one with an empty, `.` or `..` segment, or a character other than a letter, a digit and `-._~+,=:@`, is named by no rule. `allow` lists hosts the sandbox reaches untouched, such as `*.githubusercontent.com`. `env` sets variables in the sandbox to a stand-in, for a client that will not run without a token. A host with `auth = "aws"` is an AWS endpoint, such as `logs.us-west-2.amazonaws.com`: Tex signs its requests with SigV4 for `aws_service` and `aws_region`, with a session of `aws_role`, an IAM role whose name begins `glen-tool-` and which Tex assumes for each session from the org's own session, with the org's id as the external id. The role's policy is what the tool may do, so an AWS host takes no `requests`. A `cli` tool needs `connect` with a `provider`, unless every host is AWS's, when it has none. |
| `connect` | Block. People and agents sign in to the tool, in the console. `provider` is an AgentCore Identity OAuth2 provider made outside Tex; unset, Tex makes its own when the tool is created. `scopes` are what a connection asks for; changing them means everyone connects again. A sample takes no `connect`. |
| `credential` | Block. The tool's own credential, which Tex adds to every call an agent makes to it as the service, outside the sandbox. `kind` is `api-key`, a key sent as it is in `header`, or as `Authorization: Bearer` with `header` unset; `service`, an OAuth2 client's secret that Tex trades at `token_url` for a token by the client credentials grant, as `client_id`, asking for `scopes`; or `github-app`, a GitHub App's private key, with which Tex signs as the App `client_id` and trades at `token_url` (an installation's `access_tokens` endpoint) for an installation token per session, reaching the repositories in `scopes` (unset, all the installation's), so agents act on GitHub as the App. Tex's own GitHub App, connected in Org settings, GitHub, needs neither, and this provider does not take it: make that tool in the console. A `url` tool takes one, and a `cli` tool takes a `github-app` one in place of `connect`. Removing the block deletes the value from the org's vault. |
| `credential_wo` | Write-only and sensitive: the credential's value, the key or the client's secret. Terraform keeps it in neither plan nor state, and Tex keeps it in the org's vault and never shows it. Written when the tool is created and whenever `credential_wo_version` changes. Leave it out to set the value on the tool's page in the console. |
| `credential_wo_version` | Change it to write `credential_wo` again, such as to rotate the key. A plan compares it, never the value. |
| `version` | Computed. The tool's version in Tex. |

A credential's value goes only where the tool named when it was set.
While one is set, Tex refuses a change of `url`, `kind`, `header`,
`token_url` or `client_id`, unless the same apply gives a new
`credential_wo` and bumps `credential_wo_version`; the provider then
removes the old value, changes the tool and sets the new one.

Plan checks the tool's shape: exactly one of `url`, `sample`, `builtin` and `cli`,
`connect` where it is needed or refused, host names, `auth` and `user`.
Tex checks the rest at apply and the apply fails with Tex's message.

Sign-in belongs to a project, whose agents share it, or to a person, for
the tool page's Test, and happens on that page in the console. Terraform declares the tool and its `connect`, never
anyone's connection. An agent that names a tool people sign in to takes
`as = "agent"`.

Tex refuses to change the url or the provider of a tool people sign in
to, since their connections were made for that address. Replace the tool
instead, such as with `terraform apply -replace`. Refresh, drift and
`terraform import tex_tool.tickets tickets` work as for agents.

At plan, Tex checks an agent's `tools.mcp` against the tools it already
has, so one apply can create a tool and the agents that use it. At apply,
Tex refuses an agent that names a tool it does not have. Deleting a
tool first saves each agent that uses it without it, as the console's
delete does, and the apply warns naming those agents. `terraform destroy`
deletes the agents of this config first when they reference the tool as
`tex_tool.<name>.name`. A tool's policies go with it.

## Define a member

A member is a person of the org the provider's token belongs to, with
their role.

```hcl
resource "tex_member" "ana" {
  email = "ana@example.com"
  role  = "admin"
}
```

| Attribute | Notes |
|---|---|
| `email` | Required, lowercase. Changing it replaces the member. |
| `role` | Required: `admin` or `member`. An admin manages members, tools, settings and what each role has; a member makes, changes and runs the agents of the projects their roles have. |
| `state` | Computed: `active` once the person has joined, `invited` while their invitation is pending. |

A new member is invited by email. Changing `role` changes their role, and
an invitation not yet accepted is sent again with the new role.
Destroying a member ends the membership, with the person's console logins
and API tokens, or revokes the invitation. Tex refuses to demote or
remove the org's last admin. A person who is already a member or invited
is imported by email: `terraform import tex_member.ana ana@example.com`.

## Define a role and who may message an agent

A role is a named group of the org's members. It opens what it is given:
projects, and the tools, feeds, sources of events and Slack channels their
agents use. Whoever has a project may message its agents: start one, reply to
it, answer its questions and stop it. An admin says in the console, on the
project's page, which roles have it. General and a new project start with
`member`, which is everyone.

```hcl
resource "tex_role" "security" {
  name        = "security"
  description = "Runs the alert agents."
  members     = [tex_member.ana.email]
}

resource "tex_role_tool" "siem" {
  role = tex_role.security.name
  tool = tex_tool.siem.name
}
```

See [Give a project what its agents use](#give-a-project-what-its-agents-use)
for the rest.

| Attribute | Notes |
|---|---|
| `name` | Required. Kebab-case, at most 40 characters, neither `admin` nor `member`, which are built in. Changing it replaces the role. |
| `description` | Optional, up to 300 characters. What the role is for. |
| `members` | Optional set of emails, exactly who holds the role. Each must already be a member of the org: an invitation, as a new `tex_member` is, holds no role until it is accepted, so apply again once the person joins. Unset, Terraform leaves who holds the role to the console. |

On `tex_agent`, `allowed_message_senders` is an optional list. Unset, everyone
who has the agent's project may message it, and no agent may; `member` says the
same of people. Tex refuses a role an agent did not already name: give the
project to the role. An entry `agent:<name>` names
another agent, which may give this one work: it adds tasks to this
agent's queue with Tex's `add_tasks` tool. Once the list names anyone,
only those named and the admins may message the agent, so name `member`
too when an agent is listed and people should still reach it. To get a
report when the work ends, the agent that gave it must name this one in
its own list.

```hcl
resource "tex_agent" "fixer" {
  name                    = "fixer"
  allowed_message_senders = ["member", "agent:finder"]
  # instructions, model, tools, as above
}
```

Tex refuses to delete a role while an agent still names it, or while it has
something given in the console, such as a project. Tex keeps every change to
a role, who made it and when. A role is imported by name:
`terraform import tex_role.security security`.

## Set a model key

```hcl
resource "tex_model_key" "anthropic" {
  model_provider = "anthropic"
  key_wo         = var.anthropic_api_key # an ephemeral variable
  key_wo_version = 1
}
```

| Attribute | Notes |
|---|---|
| `model_provider` | Required: `anthropic`, `openai` or, on a Tex that runs OpenRouter models, `openrouter`. Changing it replaces the key. |
| `key_wo` | Required, write-only and sensitive. The org's key, which Tex checks with the model provider, keeps in the org's vault and never shows. Terraform keeps it in neither plan nor state. |
| `key_wo_version` | Change it to write `key_wo` again, such as to rotate the key. |
| `set_by`, `last4` | Computed: who set the key Tex holds and its last four characters, after the last apply or refresh. Other values mean it was set elsewhere, such as in the console. |

Destroying it removes the org's key of that provider; a refresh that finds
none set shows it as one to create. `terraform import
tex_model_key.anthropic anthropic` brings in a key set in the console.

## Allow OpenRouter hosts that keep data

Some OpenRouter models run only on hosts that may keep prompts and answers.
An org's agents may use them only once an admin says so. An org has one such
setting, so declare at most one. The provider's token must be an admin's.

```hcl
resource "tex_openrouter_kept_data" "org" {
  allowed = true
}
```

`allowed_by` and `allowed_at` say who allowed it and when. Destroying the
resource takes the yes back. `terraform import tex_openrouter_kept_data.org
org` brings in the org's setting; any id works.

## Set a tool policy

What Tex does when any agent of the org calls one function of a tool:
`auto` runs it, `approve` holds the call until a person allows it in its
session, `never` refuses it. An agent's own `policies` can only make a
function stricter. The provider's token must be an admin's.

```hcl
resource "tex_tool_policy" "close_ticket" {
  tool     = tex_tool.tickets.name
  function = "close_ticket"
  policy   = "approve"
}
```

| Attribute | Notes |
|---|---|
| `tool` | Required: the tool's name. Changing it replaces the policy. |
| `function` | Required: the function's name, as the tool lists it. Changing it replaces the policy. |
| `agent` | The one agent the policy is for, usually `tex_agent.<name>.id`: an agent's name alone is General's. It must use the tool, except Tex's own `tex`/`add_tasks`. Such as `auto` for an agent whose calls a person always allowed. Unset, every agent. An agent's own `tools.mcp` policies still hold back over it. Changing it replaces the policy. |
| `policy` | Required: `auto`, `approve` or `never`. Tex refuses `approve` or `never` while a CLI tool of the same service sends every request with its credential. |
| `agent_id` | Computed: the id of that agent, or nothing for every agent. |
| `set_by` | Computed: who set the policy Tex holds, after the last apply or refresh. |

A policy changed on the tool's page shows in the next plan. Destroying the
resource puts the function back on its tool's default, or an agent's on
the org's. `terraform import tex_tool_policy.close_ticket
tickets/close_ticket` brings in a policy set in the console, and
`tickets/close_ticket@<agent>` one agent's, by its `id`.

## Give a project GitHub repositories

The repositories that one project's agents use through Tex's GitHub App. An
owner of the GitHub account first connects it in the console, in Org
settings under GitHub, and ticks what the org may use; a project gets some of those.
The project is made in Tex. The provider's token must be an admin's.

```hcl
resource "tex_project_repositories" "security" {
  project = "Security"
  read    = ["acme/docs"]
  write   = ["acme/api"]
}
```

| Attribute | Notes |
|---|---|
| `project` | Required: the project's name in Tex, or its id, which outlives a new name. `general` is the one every org starts with. Naming another project takes them from the old one. |
| `read` | The repositories its agents only read, each as `owner/name`. |
| `write` | Those they read, push branches to, and open and merge pull requests in. Tex refuses one the org only reads. |
| `project_id` | Computed: the project's id. |

These are all the project uses: one added in the console shows as a change.
Declare one resource for a project. Destroying it leaves the project with no
repositories. `terraform import tex_project_repositories.security Security`
brings in what a project uses. GitHub shares commits among a repository and its
forks, so agents that read one may be able to read the others.

## Give every agent of a project the same settings

Instructions, who hears about runs, and skills that every agent of a project
has beside its own, one made later too. An agent does without any of them that
its `leaves_out` names. The project is made in Tex.

```hcl
resource "tex_project_settings" "security" {
  project      = "Security"
  instructions = file("${path.module}/security.md")

  notify {
    slack {
      channel = tex_project_slack_channel.alerts.channel
      on      = ["failed"]
    }
  }

  skill {
    name  = "house-style"
    files = { for f in fileset("${path.module}/skills/house-style", "**") : f => file("${path.module}/skills/house-style/${f}") }
  }
}
```

| Attribute | Notes |
|---|---|
| `project` | Required: the project's name in Tex, or its id, which outlives a new name. `general` is the one every org starts with. |
| `instructions` | What every agent reads before its own, which win where the two disagree. At most 20,000 bytes. |
| `notify` | Who hears about the runs, beside whom each agent tells: an `email` block, a `slack` block or both, as an agent's. It has no `post_to`, which stays each agent's own. The project must have the Slack channel. |
| `skill` | As an agent's. The agent's own skill of the same name takes its place, and both count towards the most an agent may have. |
| `project_id` | Computed: the project's id. |

It manages only the settings written here, and needs at least one. One left out
stays as the console has it, and one taken out of the configuration is taken
off the project, as all of them are on destroy. A plan is refused when it
would write over a setting that someone made in the console.

`terraform import tex_project_settings.security Security` takes every setting
the project has. Write each one to keep in the configuration first: the next
apply takes off those it does not name. An archived project leaves the state,
and one brought back is imported again.

## Give a project what its agents use

An agent uses only what its project has: its knowledge bases, its tools, and
the feeds, webhooks, mail and Slack channels that start it or that it posts to.
Tex refuses an agent whose project lacks one. Each resource here gives one
thing, so it works for General, which every org starts with, and leaves alone
what the console gave.

```hcl
resource "tex_knowledge_base" "runbooks" {
  name        = "runbooks"
  description = "How we run our services."

  curator {
    model          = "claude-sonnet-5-5"
    tokens_per_day = 500000
  }
}

resource "tex_project_knowledge_base" "runbooks" {
  project        = "general"
  knowledge_base = tex_knowledge_base.runbooks.name

  lifecycle {
    create_before_destroy = true
  }
}

resource "tex_agent" "on_call" {
  name           = "on-call"
  model          = "claude-opus-5-5"
  instructions   = "Look into the page."
  knowledge_base = tex_project_knowledge_base.runbooks.knowledge_base
}
```

The agent names the gift, not the knowledge base, so one apply makes all three
in order and needs no `depends_on`. `create_before_destroy` is for later: when
the gift names another knowledge base, or this one is renamed, the agent moves
to the new one before the old one goes. Without it that apply is refused.

A new knowledge base is open to everyone in the org. A tool, a feed, a source
of events or a Slack channel starts with admins alone, and a project can be
given one only once a role that has the project has it. Name each from the last:

```hcl
resource "tex_role_tool" "tickets" {
  role = "member" # everyone in the org, or a tex_role
  tool = tex_tool.tickets.name
}

resource "tex_project_tool" "tickets" {
  project = "general"
  tool    = tex_role_tool.tickets.tool

  lifecycle {
    create_before_destroy = true
  }
}

resource "tex_agent" "triage" {
  # ...
  tools {
    mcp = [{ server = tex_project_tool.tickets.tool }]
  }
}
```

General has every tool from the start, so there `tex_project_tool` changes
nothing and a destroy leaves the tool, with a warning. A new tool still needs
its `tex_role_tool` there: until a role that has General has the tool, an agent
is saved with it, with a warning, and its runs cannot use it.

| To a project | To a role | Gives |
|---|---|---|
| `tex_project_knowledge_base` | | `knowledge_base` |
| `tex_project_tool` | `tex_role_tool` | `tool` |
| `tex_project_feed` | `tex_role_feed` | `feed` |
| `tex_project_source` | `tex_role_source` | `source`: `github`, `stripe`, `hook` for the signed webhook, or `mail` |
| `tex_project_slack_channel` | `tex_role_slack_channel` | `channel`, by its id |

Each takes `project`, by name or id, or `role`. Something Tex or the console
gave shows no change until a file names it, and naming it changes nothing in
Tex. Import one as `<project>/<thing>` or `<role>/<thing>`, such as
`terraform import tex_project_tool.tickets general/tickets`.

Destroying one takes the thing away, also when Tex or the console had given it.
Tex refuses to take a thing from a project while an agent there uses it, and
names the agent. One apply may take it out of the agent and remove the gift:
the provider waits up to 20 seconds for the agent to change. These resources
need the org's project access, and a token that is an admin's.

## Set the GitHub webhook secret

The secret GitHub signs the org's webhook deliveries with, the same one
the GitHub webhook has. Agents with a `webhook` trigger start on those
deliveries. An org has one, so declare at most one. The provider's token
must be an admin's.

```hcl
resource "tex_github_webhook_secret" "org" {
  secret_wo         = var.github_webhook_secret # an ephemeral variable
  secret_wo_version = 1
}
```

| Attribute | Notes |
|---|---|
| `secret_wo` | Write-only and sensitive: 16 to 256 printable characters with no spaces. Tex keeps it in the org's vault and never shows it. Terraform keeps it in neither plan nor state. Left out, the resource keeps a secret set in the console or the API (and refuses to create while none is set), so no file need hold it; destroying the resource still removes that secret. |
| `secret_wo_version` | Change it to write `secret_wo` again, such as to rotate the secret. |
| `path` | Computed: the path on Tex's address that GitHub delivers to, for the webhook's Payload URL. |
| `set_by` | Computed: who set the secret Tex holds, after the last apply or refresh. |

Destroying it removes the secret, and Tex then refuses every delivery; a
refresh that finds none set shows it as one to create. `terraform import
tex_github_webhook_secret.org github` brings in one set in the console.

## Set the Stripe webhook secret

The signing secret of a webhook in the org's own Stripe account. Point
the webhook at Tex's address followed by `path`; agents with a `webhook`
trigger on `stripe:<event type>`, such as `stripe:invoice.payment_failed`,
start on its deliveries. The arguments, attributes, destroy and import
(`stripe`) are the GitHub one's, and the secret starts with `whsec_`, as
Stripe shows it on the webhook's page in its Dashboard.

```hcl
resource "tex_stripe_webhook_secret" "org" {
  secret_wo         = var.stripe_webhook_secret # an ephemeral variable
  secret_wo_version = 1
}
```

## Set the signed webhook secret

Any service that can sign its requests sends events to the org's signed
webhook: a POST of a JSON body to Tex's address followed by `path` and
`/<event>`, such as `/alert`, with the header `X-Tex-Signature-256` set
to `sha256=` and the HMAC-SHA256 of the body under this secret, in hex,
as GitHub signs. Agents with a `webhook` trigger on `hook:<event>` start
on those deliveries. The arguments, attributes, destroy and import
(`hook`) are the GitHub one's.

```hcl
resource "tex_signed_webhook_secret" "org" {
  secret_wo         = var.alerts_webhook_secret # an ephemeral variable
  secret_wo_version = 1
}

resource "tex_agent" "on_call" {
  # ...
  trigger {
    webhook      = "hook:alert"
    conversation = ["/host", "/rule"] # one session per host and rule
  }
}
```

## Set auto refill

When the org's credit falls below `below_cents`, Tex adds `amount_cents`
of credit and charges the card saved at the org's last top-up for it, with
the platform fee and tax. An org has one auto refill,
so declare at most one. The provider's token must be an admin's.

```hcl
resource "tex_auto_refill" "org" {
  enabled      = true
  below_cents  = 1000  # $10
  amount_cents = 5000  # $50
  cap_cents    = 30000 # $300 a month at most
}
```

| Attribute | Notes |
|---|---|
| `enabled` | Required: whether Tex refills the org's credit. |
| `below_cents` | Refill when the balance falls below this: 100 to 100000. Defaults to 500. |
| `amount_cents` | The credit one refill adds: 500 to 100000. Defaults to 2000. The card also pays the platform fee (15% with no plan, 14% on Squadron, 13% on Fleet, 12% on Armada, at least $0.80) and tax. |
| `cap_cents` | The most refills cost in a calendar month (UTC), with the platform fee and before tax: at least one refill with its fee, up to 1000000. Defaults to 20000. |
| `changed_by`, `changed_at` | Computed: who last changed it and when, after the last apply or refresh. |

A change made on the console's Billing page shows in the next plan, and
the apply after it sets the values back. Destroying the resource leaves
the org's auto refill as it is, on or off: to stop refills, apply
`enabled = false` first. `terraform import tex_auto_refill.org
org` brings in the org's current settings; any id works. Top-ups and the
card stay in the console, since a person pays them.

## Moving from meet-glen-ai/glen

A configuration written for `meet-glen-ai/glen` uses `glen_*` resources.
Each `tex_*` resource takes over its `glen_*` resource's state, so
nothing in Tex is replaced. With Terraform 1.8 or later:

1. In `required_providers`, replace `glen = { source = "meet-glen-ai/glen" }`
   with `tex = { source = "try-tex-ai/tex" }`, and rename the
   `provider "glen"` block to `provider "tex"`.
2. Rename each resource from `glen_*` to `tex_*`, along with every
   reference to it, and add a `moved` block for each:

   ```hcl
   moved {
     from = glen_agent.alert_triage
     to   = tex_agent.alert_triage
   }
   ```

3. Run `terraform init`, then `terraform plan`. The plan moves each
   resource and changes nothing. Apply it, and the `moved` blocks can go.

The provider reads `GLEN_URL` and `GLEN_API_KEY` when `TEX_URL` and
`TEX_API_KEY` are unset.

## What stays in the console

Connecting an account to a tool, sign-in, personal API tokens, sessions,
feedback and the curator inbox are people's own acts, and stay in the
console.

## Develop

Building needs Go 1.25 or later.

```sh
go build -o "$HOME/go/bin/terraform-provider-tex" .
```

To use that binary instead of the registry's, add this to
`~/.terraformrc`, with the absolute path of the directory that holds it,
and skip `terraform init` for this provider:

```hcl
provider_installation {
  dev_overrides {
    "try-tex-ai/tex" = "/home/you/go/bin"
  }
  direct {}
}
```

### Tests

```sh
go vet ./...
go test ./...
```

The tests drive the provider through Terraform, so `terraform` must be on
`PATH`. They run against an in-memory server that answers Tex's admin
API (`internal/provider/fake_test.go`).

`TestEverySpecFieldIsCarried` reads every field path of the agent,
knowledge base and tool specs from
`internal/provider/testdata/spec-fields.json`, or from the file
`GLEN_SPEC_FIELDS` names, and fails on one a resource's schema does not
carry.

With a `glen` binary and a Postgres server, the same tests also run
against a real `glen serve`:

```sh
TF_ACC=1 GLEN_BIN=/path/to/glen DATABASE_URL=postgres://postgres@127.0.0.1:5432/postgres go test ./...
```

Each test makes its own database on that server, runs `glen migrate`, and
starts its own `glen serve` on loopback with a local store and process
sandboxes. `psql` must be on `PATH`. Without `TF_ACC=1`, `GLEN_BIN` and
`DATABASE_URL`, those subtests skip.

### Reference pages

The Terraform registry shows the pages in `docs/`. `go generate ./...`
makes them from the schemas' descriptions and the files in `examples/`,
and needs `terraform` on `PATH`. Run it and commit `docs/` with any change
to a schema or an example; CI fails when they differ. A new resource needs
`examples/resources/<name>/resource.tf` and `import.sh`.

### Releases

A tag `v*` runs `.github/workflows/release.yml`, which builds the provider
with GoReleaser and signs its checksums with the release GPG key, as the
Terraform registry requires.

## License

[MPL-2.0](LICENSE).

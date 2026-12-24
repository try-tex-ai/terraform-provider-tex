resource "tex_knowledge_base" "secops" {
  name        = "secops"
  description = "What the security operations agents know about our hosts, alerts and people."
  guidance    = "One page per host group."

  curator {
    model          = "claude-opus-5-5"
    tokens_per_day = 2000000
  }
}

resource "tex_agent" "alert_triage" {
  name           = "alert-triage"
  model          = "claude-opus-5-5"
  instructions   = "Look into the alert."
  knowledge_base = tex_knowledge_base.secops.name
}

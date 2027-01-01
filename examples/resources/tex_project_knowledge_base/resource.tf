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

# It names the gift, so Terraform makes the knowledge base, gives it to the
# project, and then makes the agent.
resource "tex_agent" "on_call" {
  name           = "on-call"
  model          = "claude-opus-5-5"
  instructions   = "Look into the page."
  knowledge_base = tex_project_knowledge_base.runbooks.knowledge_base
}

# A project can be given a source that one of its roles has. Everyone is member.
resource "tex_role_source" "github" {
  role   = "member"
  source = "github"
}

resource "tex_project_source" "github" {
  project = "general"
  source  = tex_role_source.github.source

  lifecycle {
    create_before_destroy = true
  }
}

resource "tex_agent" "review" {
  name         = "review"
  model        = "claude-opus-5-5"
  instructions = "Review the pull request."

  trigger {
    webhook = "${tex_project_source.github.source}:pull_request"
  }
}

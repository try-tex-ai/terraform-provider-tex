# A project can be given a channel that one of its roles has. Everyone is member.
resource "tex_role_slack_channel" "alerts" {
  role    = "member"
  channel = "C0123ABCD"
}

resource "tex_project_slack_channel" "alerts" {
  project = "general"
  channel = tex_role_slack_channel.alerts.channel

  lifecycle {
    create_before_destroy = true
  }
}

resource "tex_agent" "alerts" {
  name         = "alerts"
  model        = "claude-opus-5-5"
  instructions = "Look into the alert."

  trigger {
    slack = tex_project_slack_channel.alerts.channel
  }
}

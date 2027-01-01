resource "tex_role" "support" {
  name        = "support"
  description = "Answers customers."
}

resource "tex_role_slack_channel" "support" {
  role    = tex_role.support.name
  channel = "C0123ABCD"
}

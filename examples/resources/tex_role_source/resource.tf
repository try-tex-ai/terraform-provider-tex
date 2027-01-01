resource "tex_role" "support" {
  name        = "support"
  description = "Answers customers."
}

resource "tex_role_source" "support" {
  role   = tex_role.support.name
  source = "stripe"
}

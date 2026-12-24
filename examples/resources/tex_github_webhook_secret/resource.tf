variable "github_webhook_secret" {
  type      = string
  ephemeral = true
}

resource "tex_github_webhook_secret" "org" {
  secret_wo         = var.github_webhook_secret
  secret_wo_version = 1
}

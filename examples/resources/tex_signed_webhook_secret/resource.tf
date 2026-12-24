variable "alerts_webhook_secret" {
  type      = string
  ephemeral = true
}

resource "tex_signed_webhook_secret" "org" {
  secret_wo         = var.alerts_webhook_secret
  secret_wo_version = 1
}

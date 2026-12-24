variable "stripe_webhook_secret" {
  type      = string
  ephemeral = true
}

resource "tex_stripe_webhook_secret" "org" {
  secret_wo         = var.stripe_webhook_secret
  secret_wo_version = 1
}

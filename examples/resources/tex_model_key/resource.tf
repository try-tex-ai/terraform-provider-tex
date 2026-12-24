variable "anthropic_api_key" {
  type      = string
  ephemeral = true
}

resource "tex_model_key" "anthropic" {
  model_provider = "anthropic"
  key_wo         = var.anthropic_api_key
  key_wo_version = 1
}

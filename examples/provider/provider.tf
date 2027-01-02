terraform {
  required_providers {
    tex = {
      source  = "try-tex-ai/tex"
      version = "~> 0.11"
    }
  }
}

provider "tex" {
  url = "https://app.trytex.ai"
  # api_key comes from TEX_API_KEY, kept out of the file.
}

resource "tex_role" "support" {
  name        = "support"
  description = "Answers customers."
}

resource "tex_feed" "zero_wire" {
  name   = "zero-wire"
  format = "rss"
  url    = "https://radar.cloudflare.com/zero-wire/feed"
}

resource "tex_role_feed" "support" {
  role = tex_role.support.name
  feed = tex_feed.zero_wire.name
}

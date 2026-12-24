resource "tex_feed" "zero_wire" {
  name     = "zero-wire"
  format   = "rss"
  url      = "https://radar.cloudflare.com/zero-wire/feed"
  baseline = false
}

resource "tex_agent" "intel" {
  name         = "intel"
  model        = "claude-opus-5-5"
  instructions = "Say whether this entry affects us."

  trigger {
    feed = tex_feed.zero_wire.name
  }
}

resource "tex_feed" "zero_wire" {
  name   = "zero-wire"
  format = "rss"
  url    = "https://radar.cloudflare.com/zero-wire/feed"
}

# A project can be given a feed that one of its roles has. Everyone is member.
resource "tex_role_feed" "zero_wire" {
  role = "member"
  feed = tex_feed.zero_wire.name
}

resource "tex_project_feed" "zero_wire" {
  project = "general"
  feed    = tex_role_feed.zero_wire.feed

  lifecycle {
    create_before_destroy = true
  }
}

resource "tex_agent" "intel" {
  name         = "intel"
  model        = "claude-opus-5-5"
  instructions = "Say whether this entry affects us."

  trigger {
    feed = tex_project_feed.zero_wire.feed
  }
}

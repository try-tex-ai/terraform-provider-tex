resource "tex_tool" "tickets" {
  name = "tickets"
  url  = "https://mcp.example.com/tickets"
}

# A project can be given a tool that one of its roles has. Everyone is member.
resource "tex_role_tool" "tickets" {
  role = "member"
  tool = tex_tool.tickets.name
}

resource "tex_project_tool" "tickets" {
  project = "general"
  tool    = tex_role_tool.tickets.tool

  lifecycle {
    create_before_destroy = true
  }
}

resource "tex_agent" "triage" {
  name         = "triage"
  model        = "claude-opus-5-5"
  instructions = "Sort the new tickets."

  tools {
    mcp = [{ server = tex_project_tool.tickets.tool }]
  }
}

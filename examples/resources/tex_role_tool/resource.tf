resource "tex_role" "support" {
  name        = "support"
  description = "Answers customers."
}

resource "tex_tool" "tickets" {
  name = "tickets"
  url  = "https://mcp.example.com/tickets"
}

resource "tex_role_tool" "support" {
  role = tex_role.support.name
  tool = tex_tool.tickets.name
}

resource "tex_tool" "tickets" {
  name = "tickets"
  url  = "https://tickets.example.com/mcp"
}

resource "tex_tool_policy" "close_ticket" {
  tool     = tex_tool.tickets.name
  function = "close_ticket"
  policy   = "approve"
}

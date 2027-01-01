resource "tex_member" "ana" {
  email = "ana@example.com"
  role  = "member"
}

# A new member is an invitation, which holds no role until they accept it.
# Once they join, apply again.
resource "tex_role" "security" {
  name        = "security"
  description = "Runs the alert agents."
  members     = [tex_member.ana.email]
}

# A role opens what it is given, such as a tool for its projects' agents.
resource "tex_tool" "siem" {
  name = "siem"
  url  = "https://mcp.example.com/siem"
}

resource "tex_role_tool" "siem" {
  role = tex_role.security.name
  tool = tex_tool.siem.name
}

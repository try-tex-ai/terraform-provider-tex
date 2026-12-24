resource "tex_member" "ana" {
  email = "ana@example.com"
  role  = "member"
}

# A new member is an invitation, which holds no role until they accept it.
# Once they join, apply again.
resource "tex_role" "security" {
  name        = "security"
  description = "Allows containment."
  members     = [tex_member.ana.email]
}

resource "tex_agent" "alert_triage" {
  name                    = "alert-triage"
  model                   = "claude-opus-5-5"
  instructions            = "Look into the alert."
  allowed_message_senders = [tex_role.security.name]
}

resource "tex_project_settings" "security" {
  project      = "Security"
  instructions = "Write plainly. Say which host and which user each finding is about."

  notify {
    slack {
      channel = "C0123ABCD"
      on      = ["failed"]
    }
  }

  skill {
    name = "house-style"
    files = {
      "SKILL.md" = <<-EOT
        ---
        name: house-style
        description: How we write a report. Use it before you write one.
        ---
        Lead with what happened, then what to do about it.
      EOT
    }
  }
}

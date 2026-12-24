resource "tex_agent" "alert_triage" {
  name         = "alert-triage"
  model        = "claude-opus-5-5"
  instructions = <<-EOT
    Look into the alert. Say who owns the host, whether it is expected,
    and what to do next.
  EOT

  trigger {
    schedule = "0 */6 * * *"
  }

  sandbox {
    egress = ["api.github.com", "*.githubusercontent.com"]
  }

  budget {
    sessions_per_day = 200
  }

  notify {
    email {
      to = ["ann@example.com"]
      on = ["failed", "needs_you"]
    }
  }
}

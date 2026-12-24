variable "datadog_api_key" {
  type      = string
  ephemeral = true
}

# An MCP server that takes a key. Tex adds the key to every call, outside
# the sandbox.
resource "tex_tool" "datadog" {
  name = "datadog"
  url  = "https://mcp.datadoghq.com/mcp"

  credential {
    kind   = "api-key"
    header = "DD-API-KEY"
  }
  credential_wo         = var.datadog_api_key
  credential_wo_version = 1
}

# An MCP server that people and agents sign in to, in the console.
resource "tex_tool" "notion" {
  name = "notion"
  url  = "https://mcp.notion.com/mcp"

  connect {}
}

resource "tex_agent" "alert_triage" {
  name         = "alert-triage"
  model        = "claude-opus-5-5"
  instructions = "Look into the alert."

  tools {
    mcp = [
      { server = tex_tool.datadog.name },
      { server = tex_tool.notion.name, as = "agent" },
    ]
  }
}

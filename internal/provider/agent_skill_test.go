package provider

import (
	"regexp"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/try-tex-ai/terraform-provider-tex/internal/tex"
)

const skillMD = "---\nname: triage-runbook\ndescription: How we triage a GuardDuty finding.\n---\n\nRun scripts/enrich.sh first.\n"

func skillConfig(extra string) string {
	return `
resource "tex_agent" "triage" {
  name         = "alert-triage"
  instructions = "# Alert triage\n"
  model        = "claude-opus-5-5"

  skill {
    name = "triage-runbook"
    files = {
      "SKILL.md"          = ` + strconv.Quote(skillMD) + `
      "scripts/enrich.sh" = "#!/bin/sh\necho ok\n"
    }
    files_base64 = { "logo.png" = "iVBORw0K" }
    executable   = ["scripts/enrich.sh"` + extra + `]
  }
}
`
}

func skillSpec() tex.AgentSpec {
	md, script, logo := skillMD, "#!/bin/sh\necho ok\n", "iVBORw0K"
	return tex.AgentSpec{
		Agent:        "alert-triage",
		Instructions: "# Alert triage\n",
		Harness:      "claude-code",
		Model:        "claude-opus-5-5",
		Skills: []tex.AgentSkill{{
			Name: "triage-runbook",
			Files: map[string]tex.SkillFile{
				"SKILL.md":          {Text: &md},
				"scripts/enrich.sh": {Text: &script, Executable: true},
				"logo.png":          {Base64: &logo},
			},
		}},
	}
}

func TestAgentSkillsRoundTripAndImport(t *testing.T) {
	t.Parallel()
	eachBackend(t, func(t *testing.T, b backend) {
		b.test(t, resource.TestCase{
			CheckDestroy: b.agentGone("alert-triage"),
			Steps: []resource.TestStep{
				{
					Config: b.config(skillConfig("")),
					Check:  b.glenHas(skillSpec(), 1),
				},
				{
					ResourceName:                         triageAddr,
					ImportState:                          true,
					ImportStateId:                        "alert-triage",
					ImportStateVerify:                    true,
					ImportStateVerifyIdentifierAttribute: "name",
				},
			},
		})
	})
}

func TestAgentSkillExecutableMustNameOneOfItsFiles(t *testing.T) {
	t.Parallel()
	key := randomKey(t)
	b := newBackend(startFake(t, key), key, false)
	b.test(t, resource.TestCase{
		Steps: []resource.TestStep{{
			Config:      b.config(skillConfig(`, "scripts/gone.sh"`)),
			ExpectError: regexp.MustCompile(`executable names scripts/gone.sh`),
		}},
	})
}

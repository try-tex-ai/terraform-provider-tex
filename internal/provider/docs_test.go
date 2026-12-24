package provider

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// exampleVariable is a variable an example declares, each a secret.
var exampleVariable = regexp.MustCompile(`(?m)^variable "(\w+)"`)

func providerSchema(t *testing.T) *tfprotov6.GetProviderSchemaResponse {
	t.Helper()
	server, err := providerserver.NewProtocol6WithError(New("test")())()
	if err != nil {
		t.Fatal(err)
	}
	got, err := server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// Every resource has an example and an import command, which its page in
// docs/ shows, and Terraform plans the example as written.
func TestExamplesPlan(t *testing.T) {
	t.Parallel()
	b := newBackend(startFake(t, "key"), "key", false)
	for name := range providerSchema(t).ResourceSchemas {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := filepath.Join("..", "..", "examples", "resources", name)
			example, err := os.ReadFile(filepath.Join(dir, "resource.tf"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(dir, "import.sh")); err != nil {
				t.Error(err)
			}
			vars := config.Variables{}
			for _, m := range exampleVariable.FindAllStringSubmatch(string(example), -1) {
				vars[m[1]] = config.StringVariable("whsec_0123456789abcdef")
			}
			b.test(t, resource.TestCase{Steps: []resource.TestStep{{
				Config:             b.config(string(example)),
				ConfigVariables:    vars,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			}}})
		})
	}
}

// code is a span of Markdown in backticks, which the registry shows as it
// is written.
var code = regexp.MustCompile("`[^`]*`")

// placeholder is one such as <name>, which outside backticks the registry
// takes for an HTML tag and leaves out of the page.
var placeholder = regexp.MustCompile(`<[a-z_ ]+>`)

// The pages in docs/ say what each argument is from its description, which
// the registry reads as Markdown.
func TestEveryArgumentIsDescribed(t *testing.T) {
	t.Parallel()
	got := providerSchema(t)
	describedBlock(t, "provider", got.Provider.Block)
	for name, s := range got.ResourceSchemas {
		describedBlock(t, name, s.Block)
	}
}

func described(t *testing.T, at, text string) {
	if text == "" {
		t.Errorf("%s has no description", at)
	}
	if p := placeholder.FindString(code.ReplaceAllString(text, "")); p != "" {
		t.Errorf("%s: %s needs backticks", at, p)
	}
}

func describedBlock(t *testing.T, at string, b *tfprotov6.SchemaBlock) {
	described(t, at, b.Description)
	for _, a := range b.Attributes {
		describedAttribute(t, at, a)
	}
	for _, n := range b.BlockTypes {
		describedBlock(t, at+"."+n.TypeName, n.Block)
	}
}

func describedAttribute(t *testing.T, at string, a *tfprotov6.SchemaAttribute) {
	at += "." + a.Name
	described(t, at, a.Description)
	if a.NestedType != nil {
		for _, n := range a.NestedType.Attributes {
			describedAttribute(t, at, n)
		}
	}
}

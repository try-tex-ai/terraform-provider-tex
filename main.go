package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/try-tex-ai/terraform-provider-tex/internal/provider"
)

// docs/ is what the Terraform registry shows: the schemas' descriptions and
// the files in examples/.
//go:generate terraform fmt -recursive examples
//go:generate go run github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs@v0.25.0 generate --provider-name tex --rendered-provider-name Tex

var version = "dev"

func main() {
	debug := flag.Bool("debug", false, "run with support for debuggers such as delve")
	flag.Parse()
	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.terraform.io/try-tex-ai/tex",
		Debug:   *debug,
	})
	if err != nil {
		log.Fatal(err)
	}
}

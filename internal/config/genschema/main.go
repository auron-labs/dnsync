// Command genschema writes the JSON Schema for the dnsync config file.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/auron-labs/dnsync/internal/config"
	"github.com/invopop/jsonschema"
)

func main() {
	out := flag.String("o", "", "output file (default stdout)")
	flag.Parse()

	reflector := jsonschema.Reflector{
		Anonymous:                  true,
		FieldNameTag:               "toml",
		RequiredFromJSONSchemaTags: true,
	}
	schema := reflector.Reflect(&config.Config{})
	schema.Title = "dnsync configuration"

	data, err := json.MarshalIndent(schema, "", "  ")
	if err == nil {
		data = append(data, '\n')
		if *out == "" {
			_, err = os.Stdout.Write(data)
		} else {
			err = os.WriteFile(*out, data, 0o600)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "genschema:", err)
		os.Exit(1)
	}
}

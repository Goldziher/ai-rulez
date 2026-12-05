package commands

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Goldziher/ai-rulez/v5/schema"
)

// newSchemaCmd prints the JSON Schema of a machine-readable output.
func newSchemaCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "schema [name]",
		Short: "Print the JSON Schema of a machine-readable output",
		Long: `Print the JSON Schema embedded in this binary for the document a command or the Go API produces:
convert-report, lint-report, content-scan, content-resolve and graph, and every other report schema.
Every document carries a "schema_version" that is the major version of its schema. Without a name the
command lists the names.`,
		Example: `  ai-rulez schema
  ai-rulez schema content-scan`,
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: schema.OutputNames(),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			if len(args) == 0 {
				for _, name := range schema.OutputNames() {
					if _, err := fmt.Fprintln(out, name); err != nil {
						return fail(err)
					}
				}
				return nil
			}
			data, err := schema.Output(args[0])
			if err != nil {
				return fail(err)
			}
			_, err = out.Write(data)
			return fail(err)
		},
	}
}

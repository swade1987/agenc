// cmd/genprime generates the AgenC CLI quick reference content by introspecting
// the Cobra command tree. The output is embedded into the binary via go:embed
// at compile time and printed by `agenc prime`. Run via: go run ./cmd/genprime
package main

import (
	"fmt"
	"log"
	"os"
	"strings"
	"text/template"

	"github.com/spf13/cobra"

	"github.com/odyssey/agenc/cmd"
)

const (
	outputFilepath    = "./internal/claudeconfig/prime_content.md"
	preambleFilepath  = "./internal/claudeconfig/prime_preamble.md"
	postambleFilepath = "./internal/claudeconfig/prime_postamble.md"
)

// commandGroup represents a top-level command and its subcommands for
// template rendering.
type commandGroup struct {
	Name        string
	Description string
	Commands    []string // names relative to the group, e.g. "cron add" under "config"
}

func main() {
	rootCmd := cmd.GetRootCmd()

	groups := buildCommandGroups(rootCmd)

	preamble, err := os.ReadFile(preambleFilepath)
	if err != nil {
		log.Fatalf("failed to read %s: %v", preambleFilepath, err)
	}

	postamble, err := os.ReadFile(postambleFilepath)
	if err != nil {
		log.Fatalf("failed to read %s: %v", postambleFilepath, err)
	}

	commandGroups, err := renderCommandGroups(groups)
	if err != nil {
		log.Fatalf("failed to render command groups: %v", err)
	}

	var sb strings.Builder
	sb.Write(preamble)
	sb.WriteString(commandGroups)
	sb.WriteString("\n")
	sb.Write(postamble)

	if err := os.WriteFile(outputFilepath, []byte(sb.String()), 0644); err != nil {
		log.Fatalf("failed to write %s: %v", outputFilepath, err)
	}

	log.Printf("Generated %s", outputFilepath)
}

// topLevelOrder defines the display order for top-level command groups.
// Commands not in this list are appended at the end under "Other Commands".
var topLevelOrder = []string{
	"mission",
	"repo",
	"config",
	"cron",
	"server",
}

// collectLeafCommands recursively walks a command tree and collects the names of
// all leaf commands (those with no visible subcommands), each prefixed with the
// names of its parents below the group. Intermediate group commands that only
// exist to hold subcommands are skipped.
func collectLeafCommands(cmd *cobra.Command, prefix string, names *[]string) {
	for _, sub := range cmd.Commands() {
		if sub.Hidden || !sub.IsAvailableCommand() {
			continue
		}

		// If this command has visible children, recurse into them
		hasVisibleChildren := false
		for _, child := range sub.Commands() {
			if !child.Hidden && child.IsAvailableCommand() {
				hasVisibleChildren = true
				break
			}
		}

		if hasVisibleChildren {
			collectLeafCommands(sub, prefix+sub.Name()+" ", names)
		} else {
			*names = append(*names, prefix+sub.Name())
		}
	}
}

// buildCommandGroups walks the Cobra command tree and organizes commands
// into groups for template rendering. Recursively descends into nested
// subcommand groups to capture all leaf commands.
func buildCommandGroups(rootCmd *cobra.Command) []commandGroup {
	groupMap := make(map[string]*commandGroup)

	for _, child := range rootCmd.Commands() {
		if child.Hidden || !child.IsAvailableCommand() {
			continue
		}

		name := child.Name()

		subcommands := child.Commands()
		if len(subcommands) > 0 {
			group := &commandGroup{
				Name:        name,
				Description: child.Short,
			}
			collectLeafCommands(child, "", &group.Commands)
			groupMap[name] = group
		}
	}

	// Build ordered result
	var groups []commandGroup
	seen := make(map[string]bool)

	for _, name := range topLevelOrder {
		if group, ok := groupMap[name]; ok {
			groups = append(groups, *group)
			seen[name] = true
		}
	}

	// Collect ungrouped top-level commands (no subcommands) into "Other Commands"
	var otherCommands []string
	for _, child := range rootCmd.Commands() {
		if child.Hidden || !child.IsAvailableCommand() {
			continue
		}
		name := child.Name()
		if seen[name] {
			continue
		}
		if _, hasGroup := groupMap[name]; hasGroup {
			// Grouped command not in topLevelOrder — append its group
			groups = append(groups, *groupMap[name])
			seen[name] = true
			continue
		}
		otherCommands = append(otherCommands, name)
	}

	if len(otherCommands) > 0 {
		groups = append(groups, commandGroup{
			Name:        "other",
			Description: "Other commands",
			Commands:    otherCommands,
		})
	}

	return groups
}

// renderCommandGroups renders the auto-generated middle section of prime_content.md
// from the Cobra command tree. The hand-written preamble and postamble live in
// prime_preamble.md and prime_postamble.md respectively and are concatenated
// around this rendered middle by main().
func renderCommandGroups(groups []commandGroup) (string, error) {
	funcMap := template.FuncMap{
		"join": func(names []string) string { return strings.Join(names, ", ") },
	}

	tmpl, err := template.New("commandGroups").Funcs(funcMap).Parse(commandGroupsTemplate)
	if err != nil {
		return "", fmt.Errorf("failed to parse template: %w", err)
	}

	var sb strings.Builder
	if err := tmpl.Execute(&sb, groups); err != nil {
		return "", fmt.Errorf("failed to execute template: %w", err)
	}

	return sb.String(), nil
}

// commandGroupsTemplate renders the CLI command list: one line per group, names
// only. Usage and descriptions are left to --help because Claude Code replaces
// SessionStart hook output over its size limit with a short preview, which would
// hide the rest of the briefing (see TestPrimeContentFitsHookOutputLimit).
// Non-"other" groups render first in topLevelOrder; the catch-all "other" group
// renders last.
var commandGroupsTemplate = `
CLI Commands
------------

This list gives names only. Run ` + "`agenc <command> --help`" + ` (for example ` + "`agenc mission --help`" + ` or ` + "`agenc mission new --help`" + `) for descriptions, arguments and flags, and ` + "`agenc --help`" + ` for the top-level commands. Some commands are interactive, so check the help before running one you have not used.

{{ range . }}{{ if ne .Name "other" }}- ` + "`agenc {{ .Name }}`" + ` ({{ .Description }}): {{ join .Commands }}
{{ end }}{{ end }}{{ range . }}{{ if eq .Name "other" }}- ` + "`agenc`" + ` ({{ .Description }}): {{ join .Commands }}
{{ end }}{{ end }}`

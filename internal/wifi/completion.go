package wifi

import (
	"maps"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

// 补全仅查本地配置和静态字段，按 Tab 不应登录设备。
func completions(cmd *cobra.Command) {
	const noFiles = cobra.ShellCompDirectiveNoFileComp
	cmd.RegisterFlagCompletionFunc("output", cobra.FixedCompletions([]string{"human", "agent", "json"}, noFiles))
	cmd.RegisterFlagCompletionFunc("url", cobra.NoFileCompletions)
	cmd.RegisterFlagCompletionFunc("profile", func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		c, err := localConfig("")
		if err != nil {
			return nil, noFiles
		}
		return slices.Sorted(maps.Keys(c.names)), noFiles
	})
	cmd.ValidArgsFunction = func(cmd *cobra.Command, args []string, word string) ([]string, cobra.ShellCompDirective) {
		if len(args) == 0 {
			names := []string{"aps", "metrics", "rf", "profiles", "capabilities", "diagnose", "top", "open", "completion"}
			names = append(names, slices.Collect(maps.Keys(miReads))...)
			names = append(names, slices.Collect(maps.Keys(tpResources))...)
			slices.Sort(names)
			return slices.Compact(names), noFiles
		}
		key := args[0]
		if key == "completion" && len(args) == 1 {
			return []string{"fish"}, noFiles
		}
		if key == "completion" || key == "profiles" {
			return nil, noFiles
		}
		if len(args) == 1 || len(args) == 2 && (args[1] == "set" || args[1] == "get") {
			profile, _ := cmd.Flags().GetString("profile")
			var names []string
			if c, err := localConfig(profile); err == nil {
				for _, name := range c.names[c.profile] {
					d := c.devices[name]
					if key != "metrics" || d.Vendor == "aruba" || d.Manager != "" {
						names = append(names, name)
					}
				}
			}
			if len(args) == 1 && key != "open" {
				names = append(names, "get")
				if key == "router" || tpEdits[key] != nil {
					names = append(names, "set")
				}
			}
			return names, noFiles
		}
		if len(args) >= 3 && args[1] == "set" {
			fields := maps.Clone(tpEdits[key])
			switch key {
			case "radio":
				fields["ax"] = "0 1"
				fields["txbf"] = "0 1"
			case "router":
				fields = map[string]string{"name": "", "locale": ""}
			}
			for _, arg := range args[3:] {
				k, _, _ := strings.Cut(arg, "=")
				delete(fields, k)
			}
			var options []string
			for k, values := range fields {
				if strings.HasPrefix(word, k+"=") {
					for _, v := range strings.Fields(values) {
						options = append(options, k+"="+v)
					}
				} else {
					options = append(options, k+"=")
				}
			}
			if !strings.Contains(word, "=") {
				return options, noFiles | cobra.ShellCompDirectiveNoSpace
			}
			return options, noFiles
		}
		return nil, noFiles
	}
}

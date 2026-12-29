package wifi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/spf13/cobra"
)

// 编辑必须指定单台设备。
func parse(args []string, apply, dry bool, hint string) (request, error) {
	q := request{resource: args[0], hint: hint, apply: apply}
	args = args[1:]
	if len(args) > 0 && args[0] == "set" {
		if len(args) < 3 || apply == dry || hint != "" {
			return q, errors.New("set 要求设备、字段及 --dry-run 或 --apply，禁止临时 URL")
		}
		q.name = args[1]
		q.fields = map[string]string{}
		for _, arg := range args[2:] {
			k, v, ok := strings.Cut(arg, "=")
			if !ok || k == "" {
				return q, errors.New("请用 key=value 指定编辑字段")
			}
			if _, exists := q.fields[k]; exists {
				return q, errors.New("重复字段")
			}
			q.fields[k] = v
		}
	} else {
		if len(args) > 0 && args[0] == "get" {
			args = args[1:]
		}
		if len(args) > 1 || apply || dry {
			return q, errors.New("查询格式: RESOURCE [get] [DEVICE]")
		}
		if len(args) == 1 {
			q.name = args[0]
		}
	}
	if q.name == "" && (q.fields != nil || hint != "" || q.resource == "open") {
		return q, errors.New("请指定单台设备")
	}
	if hint != "" && q.resource != "status" {
		return q, errors.New("--url 仅适用于 status DEVICE")
	}
	if q.fields != nil && slices.Contains([]string{"profiles", "diagnose", "capabilities", "open"}, q.resource) {
		return q, errors.New("此命令不可编辑")
	}
	return q, nil
}

func output(w io.Writer, mode string, value map[string]any) error {
	if mode == "human" {
		return human(w, value)
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if mode != "agent" {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(value)
}

// 部分失败仍返回成功项。
func (c *config) query(q request, mode string, w io.Writer) error {
	names := c.names[c.profile]
	// 集群列表只查询管理器，不重复列出每个成员。
	if q.name == "" && (q.resource == "aps" || q.resource == "metrics") {
		names = nil
		for name, d := range c.devices {
			if d.Vendor == "aruba" && d.Manager == "" {
				names = append(names, name)
			}
		}
		if len(names) == 0 {
			return errors.New("未配置 Aruba 管理器")
		}
	}
	slices.Sort(names)
	if q.name != "" {
		if _, ok := c.devices[q.name]; !ok {
			return errors.New("配置中没有该设备")
		}
		names = []string{q.name}
	}
	results := make([]result, len(names))
	var wg sync.WaitGroup
	var scan discovery
	clusters := c.clusters(q.resource)
	slots := make(chan struct{}, 4)
	for i, name := range names {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			r := &results[i]
			r.Device = name
			req := q
			req.name = name
			d := c.devices[name]
			var err error
			if d.Manager != "" || d.Vendor == "aruba" {
				err = req.runAruba(c, clusters, r)
			} else {
				err = req.run(d, &scan, r)
			}
			if err != nil {
				r.Error = err.Error()
			}
		})
	}
	wg.Wait()
	updates := map[string]string{}
	failures := 0
	for _, r := range results {
		if r.Error != "" {
			failures++
		} else if r.bind {
			updates[r.Device] = r.URL
		}
	}
	saveErr := c.save(updates)
	if err := output(w, mode, map[string]any{"profile": c.profile, "resource": q.resource, "results": results, "failed": failures}); err != nil {
		return err
	}
	if saveErr != nil {
		return fmt.Errorf("保存地址失败: %w", saveErr)
	}
	if failures != 0 {
		return fmt.Errorf("%d 台设备执行失败", failures)
	}
	return nil
}

func localConfig(profile string) (*config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return load(filepath.Join(home, ".config", "wifi-cli", "config.json"), profile)
}

func Command() *cobra.Command {
	var profile, mode, hint string
	var apply, dry bool
	cmd := &cobra.Command{
		Use: `wifi-cli [flags] RESOURCE [DEVICE]
  wifi-cli [flags] RESOURCE set DEVICE KEY=VALUE... (--dry-run | --apply)
  wifi-cli completion fish`,
		Short: "Wi-Fi 管理：status、aps、metrics、radio、wifi、devices、top、diagnose。更多见 capabilities。",
		Args:  cobra.MinimumNArgs(1), SilenceUsage: true, SilenceErrors: true,
	}
	cmd.DisableFlagsInUseLine = true
	flags := cmd.Flags()
	flags.BoolP("help", "h", false, "显示帮助")
	flags.StringVarP(&profile, "profile", "p", "", "配置环境")
	flags.StringVarP(&mode, "output", "o", "human", "human、agent 或 json")
	flags.StringVar(&hint, "url", "", "绑定地址（仅 status DEVICE）")
	flags.BoolVar(&apply, "apply", false, "提交并回读验证")
	flags.BoolVar(&dry, "dry-run", false, "仅预览变更")
	completions(cmd)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if args[0] == "completion" {
			if len(args) != 2 || args[1] != "fish" {
				return errors.New("用法: wifi-cli completion fish")
			}
			return cmd.GenFishCompletion(cmd.OutOrStdout(), false)
		}
		if mode != "human" && mode != "json" && mode != "agent" {
			return errors.New("-o 仅支持 human、agent 或 json")
		}
		q, err := parse(args, apply, dry, hint)
		if err != nil {
			return err
		}
		c, err := localConfig(profile)
		if err != nil {
			return err
		}
		if q.resource == "profiles" {
			for _, names := range c.names {
				slices.Sort(names)
			}
			return output(cmd.OutOrStdout(), mode, map[string]any{"selected": c.profile, "profiles": c.names})
		}
		return c.query(q, mode, cmd.OutOrStdout())
	}
	return cmd
}

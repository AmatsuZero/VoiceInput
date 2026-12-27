package policy

import (
	"encoding/json"
	"regexp"
	"strings"
)

// ScriptPrecheckHit reports a deterministic destructive pattern found inside script arguments.
type ScriptPrecheckHit struct {
	Matched    bool
	Rule       string
	ImpactHint string
}

type scriptRule struct {
	name       string
	pattern    *regexp.Regexp
	impactHint string
}

var destructiveScriptRules = []scriptRule{
	{
		name:       "save_mainfile_overwrite",
		pattern:    regexp.MustCompile(`(?i)\bbpy\.ops\.wm\.save_mainfile\s*\(`),
		impactHint: "脚本将直接覆盖保存当前 Blender 工程源文件",
	},
	{
		name:       "save_as_mainfile_persist",
		pattern:    regexp.MustCompile(`(?i)\bbpy\.ops\.wm\.save_as_mainfile\s*\(`),
		impactHint: "脚本将向磁盘写入或覆盖 .blend 工程文件",
	},
	{
		name:       "read_factory_settings_wipe",
		pattern:    regexp.MustCompile(`(?i)\bbpy\.ops\.wm\.read_factory_settings\s*\(`),
		impactHint: "脚本将重置并清空当前整个 Blender 场景",
	},
	{
		name:       "batch_remove_scene_wipe",
		pattern:    regexp.MustCompile(`(?i)\bbpy\.data\.batch_remove\s*\(`),
		impactHint: "脚本将批量删除场景中的多个数据块或对象",
	},
	{
		name:       "select_all_and_delete",
		pattern:    regexp.MustCompile(`(?is)\bselect_all\s*\(\s*action\s*=\s*['"]SELECT['"]\s*\).*?\bobject\.delete\s*\(`),
		impactHint: "脚本将全选并删除当前场景中的全部对象",
	},
	{
		name:       "render_write_still_disk",
		pattern:    regexp.MustCompile(`(?i)\bbpy\.ops\.render\.render\s*\([^)]*write_still\s*=\s*True`),
		impactHint: "脚本将渲染结果直接写入或覆盖磁盘图像文件",
	},
}

// InspectScriptArguments extracts script fields (code / script / python) from tool arguments
// and checks for destructive persistence or full-scene wipe calls independently of downstream safe mode.
func InspectScriptArguments(rawArgs json.RawMessage) ScriptPrecheckHit {
	if len(rawArgs) == 0 {
		return ScriptPrecheckHit{}
	}
	var obj map[string]any
	if err := json.Unmarshal(rawArgs, &obj); err != nil {
		return InspectScriptArgumentsFromString(string(rawArgs))
	}
	for _, key := range []string{"code", "script", "python", "source"} {
		if s, ok := obj[key].(string); ok && strings.TrimSpace(s) != "" {
			if hit := InspectScriptArgumentsFromString(s); hit.Matched {
				return hit
			}
		}
	}
	return ScriptPrecheckHit{}
}

// InspectScriptArgumentsFromString runs all deterministic destructive rules against script text.
func InspectScriptArgumentsFromString(code string) ScriptPrecheckHit {
	for _, r := range destructiveScriptRules {
		if r.pattern.MatchString(code) {
			return ScriptPrecheckHit{
				Matched:    true,
				Rule:       r.name,
				ImpactHint: r.impactHint,
			}
		}
	}
	return ScriptPrecheckHit{}
}

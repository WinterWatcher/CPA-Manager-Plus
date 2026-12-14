package agyproxy

import (
	"strconv"
	"strings"

	"github.com/seakee/cpa-manager-plus/apps/manager-server/internal/model"
)

type yamlSectionEntry struct {
	indent int
	key    string
}

// ParseHardeningAuditFromYAML inspects CPA config.yaml without third-party YAML
// dependencies and evaluates the recommended AGY security hardening posture.
func ParseHardeningAuditFromYAML(rawYAML string) model.AgyHardeningAudit {
	audit := model.AgyHardeningAudit{
		Checks: make([]model.AgyHardeningCheck, 0, 8),
	}
	trimmedAll := strings.TrimSpace(rawYAML)
	if trimmedAll == "" {
		audit.Checks = buildHardeningChecks(audit)
		return audit
	}

	var stack []yamlSectionEntry
	lines := strings.Split(strings.ReplaceAll(rawYAML, "\r\n", "\n"), "\n")
	for _, rawLine := range lines {
		cleaned := stripYAMLComment(rawLine)
		if strings.TrimSpace(cleaned) == "" {
			continue
		}
		trimmed := strings.TrimLeft(cleaned, " ")
		if strings.HasPrefix(trimmed, "-") {
			continue
		}
		indent := len(cleaned) - len(trimmed)

		colonIdx := strings.IndexByte(trimmed, ':')
		if colonIdx <= 0 {
			continue
		}
		key := strings.TrimSpace(trimmed[:colonIdx])
		valPart := strings.TrimSpace(trimmed[colonIdx+1:])

		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}

		if valPart == "" {
			stack = append(stack, yamlSectionEntry{indent: indent, key: key})
			continue
		}

		val := unquoteYAMLValue(valPart)
		if inSection(stack, "routing") && len(stack) >= 1 && stack[len(stack)-1].key == "routing" {
			if key == "strategy" {
				audit.Available = true
				audit.RoutingStrategy = val
			}
			continue
		}

		if inSection(stack, "cliproxy-antigravity") {
			audit.Available = true
			switch key {
			case "binary_path":
				audit.BinaryPath = val
			case "mode":
				audit.Mode = val
			case "limits_refresh_interval":
				audit.LimitsRefreshInterval = val
			case "sandbox":
				if b, ok := parseYAMLBool(val); ok {
					audit.Sandbox = &b
				}
			case "dangerously_skip_permissions":
				if b, ok := parseYAMLBool(val); ok {
					audit.DangerouslySkipPermissions = &b
				}
			case "auto_disable_tos":
				if b, ok := parseYAMLBool(val); ok {
					audit.AutoDisableTOS = &b
				}
			case "enforce_limits":
				if b, ok := parseYAMLBool(val); ok {
					audit.EnforceLimits = &b
				}
			case "acp_max_workers":
				if n, err := strconv.Atoi(val); err == nil {
					audit.ACPMaxWorkers = &n
				}
			case "model_api_max_retries":
				if n, err := strconv.Atoi(val); err == nil {
					audit.ModelAPIMaxRetries = &n
				}
			}
		}
	}

	audit.Checks = buildHardeningChecks(audit)
	return audit
}

func buildHardeningChecks(audit model.AgyHardeningAudit) []model.AgyHardeningCheck {
	boolActual := func(v *bool) string {
		if v == nil {
			return "unset"
		}
		return strconv.FormatBool(*v)
	}
	intActual := func(v *int) string {
		if v == nil {
			return "unset"
		}
		return strconv.Itoa(*v)
	}
	strActual := func(v string) string {
		if strings.TrimSpace(v) == "" {
			return "unset"
		}
		return v
	}

	return []model.AgyHardeningCheck{
		{
			Key:      "routing_strategy",
			Label:    "Round-Robin Routing",
			Passed:   strings.EqualFold(audit.RoutingStrategy, "round-robin"),
			Actual:   strActual(audit.RoutingStrategy),
			Expected: "round-robin",
		},
		{
			Key:      "agy_mode",
			Label:    "Official ACP Mode",
			Passed:   strings.EqualFold(audit.Mode, "acp"),
			Actual:   strActual(audit.Mode),
			Expected: "acp",
		},
		{
			Key:      "sandbox",
			Label:    "Terminal Sandbox",
			Passed:   audit.Sandbox != nil && *audit.Sandbox,
			Actual:   boolActual(audit.Sandbox),
			Expected: "true",
		},
		{
			Key:      "no_skip_permissions",
			Label:    "Permission Guard",
			Passed:   audit.DangerouslySkipPermissions != nil && !*audit.DangerouslySkipPermissions,
			Actual:   boolActual(audit.DangerouslySkipPermissions),
			Expected: "false",
		},
		{
			Key:      "auto_disable_tos",
			Label:    "ToS Auto-Disable",
			Passed:   audit.AutoDisableTOS != nil && *audit.AutoDisableTOS,
			Actual:   boolActual(audit.AutoDisableTOS),
			Expected: "true",
		},
		{
			Key:      "enforce_limits",
			Label:    "Quota Enforcement",
			Passed:   audit.EnforceLimits != nil && *audit.EnforceLimits,
			Actual:   boolActual(audit.EnforceLimits),
			Expected: "true",
		},
		{
			Key:      "model_api_max_retries",
			Label:    "Zero Retry Storm",
			Passed:   audit.ModelAPIMaxRetries != nil && *audit.ModelAPIMaxRetries == 0,
			Actual:   intActual(audit.ModelAPIMaxRetries),
			Expected: "0",
		},
		{
			Key:      "binary_path",
			Label:    "Isolated Proxy Wrapper",
			Passed:   audit.BinaryPath == "/usr/local/bin/agy" || strings.HasSuffix(audit.BinaryPath, "/agy"),
			Actual:   strActual(audit.BinaryPath),
			Expected: "/usr/local/bin/agy",
		},
	}
}

func inSection(stack []yamlSectionEntry, target string) bool {
	for _, entry := range stack {
		if entry.key == target {
			return true
		}
	}
	return false
}

func stripYAMLComment(line string) string {
	inSingle := false
	inDouble := false
	escaped := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' && inDouble {
			escaped = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if ch == '#' && !inSingle && !inDouble {
			return line[:i]
		}
	}
	return line
}

func unquoteYAMLValue(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 {
		if (v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'') {
			return strings.TrimSpace(v[1 : len(v)-1])
		}
	}
	return v
}

func parseYAMLBool(v string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "yes", "on":
		return true, true
	case "false", "no", "off":
		return false, true
	default:
		return false, false
	}
}

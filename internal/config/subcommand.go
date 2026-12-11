package config

import (
	"fmt"
	"strings"
	"unicode"
)

// builtinGlobalValueFlags lists well-known pre-subcommand flags that consume
// the following argument as their value for major CLIs. Only flags that
// unconditionally require a value are listed (optional-arg flags such as
// GNU make's -j or git's --exec-path are intentionally omitted).
var builtinGlobalValueFlags = map[string][]string{
	"git": {
		"-C", "-c",
		"--git-dir", "--work-tree", "--namespace", "--super-prefix", "--config-env",
	},
	"docker": {
		"-c", "--context",
		"-H", "--host",
		"-l", "--log-level",
		"--config",
		"--tlscacert", "--tlscert", "--tlskey",
	},
	"docker-compose": {
		"-f", "--file",
		"-p", "--project-name",
		"--profile", "--project-directory", "--env-file",
		"-H", "--host",
		"-c", "--context",
		"--log-level",
	},
	"podman": {
		"-c", "--connection",
		"--url", "--identity", "--log-level",
		"--root", "--runroot", "--runtime",
		"--storage-driver", "--storage-opt", "--tmpdir",
		"--cgroup-manager", "--events-backend", "--network-cmd-path",
	},
	"kubectl": {
		"-n", "--namespace",
		"-s", "--server",
		"-v", "--v",
		"--context", "--kubeconfig", "--cluster", "--user",
		"--as", "--as-group", "--as-uid",
		"--cache-dir", "--certificate-authority", "--client-certificate", "--client-key",
		"--token", "--request-timeout", "--tls-server-name",
	},
	"helm": {
		"-n", "--namespace",
		"--kube-context", "--kubeconfig", "--kube-apiserver",
		"--kube-as-user", "--kube-as-group", "--kube-ca-file", "--kube-token",
		"--registry-config", "--repository-cache", "--repository-config",
	},
	"npm": {
		"-C", "--prefix",
		"--userconfig", "--globalconfig", "--cache", "--registry", "--loglevel",
		"-w", "--workspace",
	},
	"pnpm": {
		"-C", "--dir",
		"-F", "--filter",
		"--workspace-concurrency", "--loglevel",
	},
	"yarn": {
		"--cwd", "--modules-folder", "--cache-folder", "--global-folder", "--registry",
	},
	"cargo": {
		"-C", "-Z",
		"--config", "--color", "--target-dir", "--manifest-path",
	},
	"make": {
		"-C", "--directory",
		"-f", "--file", "--makefile",
		"-I", "--include-dir",
		"-o", "--old-file", "--assume-old",
		"-W", "--what-if", "--new-file", "--assume-new",
		"-E", "--eval",
	},
	"aws": {
		"--profile", "--region", "--output", "--endpoint-url", "--color",
		"--cli-connect-timeout", "--cli-read-timeout", "--ca-bundle",
	},
	"gcloud": {
		"--project", "--configuration", "--account", "--impersonate-service-account",
		"--verbosity", "--format", "--filter", "--flags-file", "--billing-project",
	},
	"uv": {
		"--directory", "--project", "--config-file", "--cache-dir", "--color",
		"-p", "--python",
	},
	"terraform": {
		"-chdir",
	},
	"tofu": {
		"-chdir",
	},
	"poetry": {
		"-C", "--directory",
		"-P", "--project",
	},
	"systemctl": {
		"-H", "--host",
		"-M", "--machine",
		"-t", "--type",
		"-n", "--lines",
		"-o", "--output",
		"--root",
		"-p", "--property",
	},
}

func validateGlobalValueFlag(raw string) (string, error) {
	f := strings.TrimSpace(raw)
	if f == "" || f == "-" || f == "--" || !strings.HasPrefix(f, "-") {
		return "", fmt.Errorf("invalid flag %q (must start with '-' and not be '-' or '--')", raw)
	}
	if strings.ContainsRune(f, '=') {
		return "", fmt.Errorf("invalid flag %q (specify flag name without '=value')", raw)
	}
	for _, r := range f {
		if unicode.IsSpace(r) {
			return "", fmt.Errorf("invalid flag %q (must not contain whitespace)", raw)
		}
	}
	return f, nil
}

func validateGlobalValueFlags(scope string, flags []string) ([]string, error) {
	if len(flags) == 0 {
		return flags, nil
	}
	normalized := make([]string, len(flags))
	for i, raw := range flags {
		f, err := validateGlobalValueFlag(raw)
		if err != nil {
			return nil, fmt.Errorf("%s[%d]: %w", scope, i, err)
		}
		normalized[i] = f
	}
	return normalized, nil
}

func baseValueFlagsForCommand(cmdBase string, configured map[string][]string) map[string]struct{} {
	var set map[string]struct{}
	add := func(items []string) {
		if len(items) == 0 {
			return
		}
		if set == nil {
			set = make(map[string]struct{}, len(items))
		}
		for _, item := range items {
			if f := strings.TrimSpace(item); f != "" {
				set[f] = struct{}{}
			}
		}
	}

	if builtins, ok := builtinGlobalValueFlags[strings.ToLower(cmdBase)]; ok {
		add(builtins)
	}
	// User-configured [global_value_flags] keys follow the same exact
	// normalizeCommandName match semantics as [[commands]].name on Unix.
	for k, flags := range configured {
		if normalizeCommandName(k) == cmdBase {
			add(flags)
		}
	}
	return set
}

func mergeValueFlags(base map[string]struct{}, extra []string) map[string]struct{} {
	if len(extra) == 0 {
		return base
	}
	out := make(map[string]struct{}, len(base)+len(extra))
	for k := range base {
		out[k] = struct{}{}
	}
	for _, item := range extra {
		if f := strings.TrimSpace(item); f != "" {
			out[f] = struct{}{}
		}
	}
	return out
}

// extractSubcommand returns the first subcommand token in args, skipping
// leading boolean flags and any value-taking global flags (including their
// separate value arguments, inline '=value' forms, attached short-flag values
// such as '-C/path', and bundled short-flag clusters such as '-pC /path').
func extractSubcommand(args []string, valueFlags map[string]struct{}) string {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return ""
		}
		if !strings.HasPrefix(arg, "-") {
			return arg
		}
		if arg == "-" || len(valueFlags) == 0 {
			continue
		}
		// Inline value (e.g. --context=prod, -chdir=./infra): value is self-contained.
		if strings.ContainsRune(arg, '=') {
			continue
		}
		// Exact flag match (e.g. -C, --context, -chdir): consume next argument.
		if _, ok := valueFlags[arg]; ok {
			i++
			continue
		}
		// Single-dash short-flag cluster or attached value (e.g. -C/path or -pC /path).
		if !strings.HasPrefix(arg, "--") && len(arg) > 2 {
			for j := 1; j < len(arg); j++ {
				shortFlag := "-" + arg[j:j+1]
				if _, ok := valueFlags[shortFlag]; ok {
					if j == len(arg)-1 {
						// Value-taking short flag is last in cluster: consumes next arg.
						i++
					}
					// Otherwise arg[j+1:] is the attached value; do not consume next arg.
					break
				}
			}
		}
	}
	return ""
}

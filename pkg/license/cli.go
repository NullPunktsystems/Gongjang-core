package license

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultRefreshAPIURL is the default Nullpunkt license refresh API endpoint.
const DefaultRefreshAPIURL = "https://api-sandbox.nullpunkt.xenoo.dev"

// CLIConfig configures the shared `license status|refresh` CLI subcommand.
type CLIConfig struct {
	AppName       string
	DefaultAPIURL string
	HTTPClient    *http.Client
	VerifyOpts    VerifyOptions
}

// ExtractGlobalLicenseFlag extracts --license <path> or --license=<path>
// (and single-dash variants) from raw CLI arguments so the flag works before
// or after any subcommand.
func ExtractGlobalLicenseFlag(args []string) (licPath string, rest []string) {
	rest = make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--license" || arg == "-license" {
			if i+1 < len(args) {
				licPath = args[i+1]
				i++
			}
			continue
		}
		if strings.HasPrefix(arg, "--license=") {
			licPath = strings.TrimPrefix(arg, "--license=")
			continue
		}
		if strings.HasPrefix(arg, "-license=") {
			licPath = strings.TrimPrefix(arg, "-license=")
			continue
		}
		rest = append(rest, arg)
	}
	return strings.TrimSpace(licPath), rest
}

// RunLicenseCLI executes the shared `license status [--json|--human]` and
// `license refresh [--token] [--api] [--out]` subcommands against gate,
// writing output to stdout/stderr and returning a POSIX exit code (0 or 1).
func RunLicenseCLI(
	ctx context.Context,
	gate *ProcessGate,
	args []string,
	cfg CLIConfig,
	stdout, stderr io.Writer,
) int {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	if gate == nil {
		fmt.Fprintln(stderr, "license: nil ProcessGate")
		return 1
	}
	if ctx == nil {
		ctx = context.Background()
	}

	apiDefault := strings.TrimSpace(cfg.DefaultAPIURL)
	if apiDefault == "" {
		apiDefault = DefaultRefreshAPIURL
	}

	sub := "status"
	subArgs := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = strings.ToLower(strings.TrimSpace(args[0]))
		subArgs = args[1:]
	}

	switch sub {
	case "status":
		fs := flag.NewFlagSet("license status", flag.ContinueOnError)
		fs.SetOutput(stderr)
		asJSON := fs.Bool("json", false, "Print JSON license status")
		human := fs.Bool("human", false, "Print concise human-readable license status")
		if err := fs.Parse(subArgs); err != nil {
			return 1
		}

		st := gate.Active()
		if *human && !*asJSON {
			mode := "EVALUATION"
			if st.Valid && st.Unlocked {
				mode = "LICENSED"
			}
			tier := "evaluation"
			if st.Payload != nil && st.Payload.Tier != "" {
				tier = st.Payload.Tier
			}
			fmt.Fprintf(stdout, "LICENSE %s (%s) · tier=%s · watermark=%v · source=%s\n",
				mode, st.Code, tier, st.RequiresWatermark(), st.Source)
			return 0
		}

		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(st); err != nil {
			fmt.Fprintf(stderr, "encode license status: %v\n", err)
			return 1
		}
		return 0

	case "refresh":
		fs := flag.NewFlagSet("license refresh", flag.ContinueOnError)
		fs.SetOutput(stderr)
		token := fs.String("token", "", "Nullpunkt refresh token (e.g. NP-PRO-...)")
		apiURL := fs.String("api", apiDefault, "Nullpunkt license refresh API base URL")
		outPath := fs.String("out", gate.LicenseFlagPath(), "Destination .nplic file path")
		if err := fs.Parse(subArgs); err != nil {
			return 1
		}

		if strings.TrimSpace(*token) == "" {
			fmt.Fprintln(stderr, "license refresh: --token NP-PRO-... is required")
			return 1
		}
		reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()

		res, err := RefreshFromAPI(reqCtx, cfg.HTTPClient, *apiURL, *token, *outPath, cfg.VerifyOpts)
		if err != nil {
			fmt.Fprintf(stderr, "license refresh: %v\n", err)
			return 1
		}
		gate.SetStatus(res.Status)

		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(res); err != nil {
			fmt.Fprintf(stderr, "encode license refresh result: %v\n", err)
			return 1
		}
		return 0

	default:
		fmt.Fprintf(stderr, "license: unknown subcommand %q (expected status|refresh)\n", sub)
		return 1
	}
}

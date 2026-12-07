package cli

import (
	"context"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func domainCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "domain",
		Short: "Bind custom domains to a site, check their DNS and get HTTPS certificates.",
		Long: strings.TrimSpace(`Manage a site's custom domains, as in the editor's Settings → Domains.

Binding a domain takes three steps: bind it (creght domain add), add a CNAME
record pointing it at the site's system domain at your DNS provider, then let
the platform verify the DNS and issue a free Let's Encrypt certificate. add
does all it can at once and prints the record to add; once DNS has spread, run
creght domain status, which re-checks DNS and says what is still missing, and
creght domain ssl for the certificate.

Custom domains serve the published version of the site (creght publish), not
the preview. Inside a pulled workspace --site_id is optional.`),
		Example: strings.TrimSpace(`  creght domain list
  creght domain add www.example.com
  creght domain status www.example.com
  creght domain ssl www.example.com
  creght domain primary www.example.com
  creght domain remove old.example.com --yes`),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDomain(ctx, originalArgsAfter(rawArgs, []string{"domain"}))
		},
	}
	sub := func(use, short string, flags func(*pflag.FlagSet), opts ...cmdOpt) *cobra.Command {
		return legacyCommandPass(ctx, rawArgs, []string{"domain"}, use, short, runDomain, flags, opts...)
	}
	cmd.AddCommand(sub("list", "List the site's custom domains with their DNS and HTTPS state.", addDomainJSONFlags,
		withLong(`List the site's system domain and its custom domains: which one is primary,
whether DNS was verified at the last check, and the HTTPS certificate's expiry.
The DNS column is the result of the last check; creght domain status re-checks.`)))
	cmd.AddCommand(sub("add <domain>", "Bind a domain to the site; verify DNS and get a certificate if DNS is ready.", func(flags *pflag.FlagSet) {
		addSiteTargetFlags(flags)
		flags.Bool("primary", false, "Make it the primary domain: the system domain and other domains redirect to it.")
	}, withLong(`Bind a domain to the site and print the CNAME record to add at your DNS
provider. If the domain already points at the site, add also verifies it and
requests a Let's Encrypt certificate, so the domain is ready in one step.

A root domain (example.com) cannot hold a CNAME at most DNS providers: use the
provider's ALIAS / ANAME / CNAME flattening, or bind www.example.com.`),
		withExample(`  creght domain add www.example.com
  creght domain add example.com --primary`)))
	cmd.AddCommand(sub("status <domain>", "Re-check a domain's DNS now and show the record, DNS and HTTPS state.", addDomainJSONFlags,
		withLong(`Check live whether the domain's DNS points at the site (the result is saved,
like the editor's Verify button), then show the CNAME record it needs, why DNS
does not resolve to the site when it does not, the HTTPS certificate's state,
and the next step.`)))
	cmd.AddCommand(sub("ssl <domain>", "Request or renew a free Let's Encrypt certificate for a domain.", addSiteTargetFlags,
		withLong(`Request a Let's Encrypt certificate for a bound domain whose DNS points at the
site. The platform renews certificates by itself; a manual request is refused
while the current certificate has more than about 20 days left, and allowed
once per domain every 2 minutes.`)))
	cmd.AddCommand(sub("primary <domain>", "Make a domain the primary one (others redirect to it), or --unset.", func(flags *pflag.FlagSet) {
		addSiteTargetFlags(flags)
		flags.Bool("unset", false, "Stop the domain being the primary domain.")
	}))
	cmd.AddCommand(sub("remove <domain>", "Unbind a domain from the site.", func(flags *pflag.FlagSet) {
		addSiteTargetFlags(flags)
		flags.Bool("yes", false, "Skip the confirmation prompt (required when not run in a terminal).")
	}))
	return cmd
}

func addDomainJSONFlags(flags *pflag.FlagSet) {
	addSiteTargetFlags(flags)
	flags.Bool("json", false, "Output JSON.")
}

func envCommand(ctx context.Context, rawArgs []string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "env",
		Short: "Manage the project's environment variables and secrets for Func.",
		Long: strings.TrimSpace(`Manage the environment variables Func backend code reads, as in the editor's
Backend → Environment variables. They belong to the project, so every site in
it shares them.

A secret's value is write-only: nobody can read it back, list shows ******.
A variable's value is readable. New variables are secrets unless
--type=variable.

Like gh secret set, the value is never a NAME=VALUE argument: set prompts for
it without echoing, reads it from stdin, or takes --body; -f loads a dotenv
file. Inside a pulled workspace --site_id is optional.`),
		Example: strings.TrimSpace(`  creght env list
  creght env set OPENAI_API_KEY                 # prompts, input hidden
  creght env set OPENAI_API_KEY < key.txt
  printf %s "$TOKEN" | creght env set API_TOKEN
  creght env set SITE_NAME --type=variable --body="My site"
  creght env set -f .env
  creght env unset OLD_KEY`),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runEnv(ctx, originalArgsAfter(rawArgs, []string{"env"}))
		},
	}
	sub := func(use, short string, flags func(*pflag.FlagSet), opts ...cmdOpt) *cobra.Command {
		return legacyCommandPass(ctx, rawArgs, []string{"env"}, use, short, runEnv, flags, opts...)
	}
	cmd.AddCommand(sub("list", "List the project's environment variables; secret values are never shown.", func(flags *pflag.FlagSet) {
		addSiteTargetFlags(flags)
		flags.Bool("json", false, "Output JSON (secret values are never included).")
	}))
	cmd.AddCommand(sub("set <NAME>", "Create or update a variable; the value comes from a prompt, stdin, --body or -f.", func(flags *pflag.FlagSet) {
		addSiteTargetFlags(flags)
		flags.String("body", "", "The value. Without it the value is read from stdin, or prompted for (hidden) in a terminal.")
		flags.String("type", "", "secret (write-only; the default for new variables) or variable (readable). Unchanged for an existing variable unless given.")
		flags.String("desc", "", "Description. Unchanged for an existing variable unless given.")
		flags.StringP("env-file", "f", "", "Set every NAME=VALUE in a dotenv file.")
	}, withLong(`Create a variable, or change an existing one. Updating a value keeps the
variable's type and description unless --type / --desc are given.

The value comes from, in order: --body; stdin when it is piped or redirected
(a trailing newline is dropped); a hidden prompt when stdin is a terminal.
Passing the value as NAME=VALUE is refused, so it never lands in shell
history. -f sets every NAME=VALUE line of a dotenv file (# comments, export
prefixes and quoted values are understood).`)))
	cmd.AddCommand(sub("unset <NAME>", "Delete a variable.", addSiteTargetFlags))
	return cmd
}

package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/creght-dev/creght-cli/internal/creght"
)

// runDomain manages a site's custom domains: the same operations as the
// editor's Settings → Domains page, through the same backend endpoints.
//
// Binding a domain takes three steps on the platform: bind it, point its DNS at
// the site's system domain with a CNAME, then verify the DNS and get an HTTPS
// certificate. add does the first and, when DNS already points at the site,
// the other two; status re-runs the DNS check and shows what is still missing;
// ssl requests the certificate on its own.
func runDomain(ctx context.Context, args []string) error {
	if len(args) == 0 {
		printDomainUsage()
		return nil
	}
	switch args[0] {
	case "list", "ls":
		return runDomainList(ctx, args[1:])
	case "add":
		return runDomainAdd(ctx, args[1:])
	case "status":
		return runDomainStatus(ctx, args[1:])
	case "ssl":
		return runDomainSSL(ctx, args[1:])
	case "primary":
		return runDomainPrimary(ctx, args[1:])
	case "remove", "rm":
		return runDomainRemove(ctx, args[1:])
	case "help", "-h", "--help":
		printDomainUsage()
		return nil
	default:
		return fmt.Errorf("unknown domain command: %s", args[0])
	}
}

func printDomainUsage() {
	fmt.Println(`creght domain

Usage:
  creght domain list [--json]
  creght domain add <domain> [--primary]
  creght domain status <domain> [--json]
  creght domain ssl <domain>
  creght domain primary <domain> [--unset]
  creght domain remove <domain> [--yes]

Inside a pulled workspace --site_id is optional.`)
}

// domainTarget is what every domain subcommand settles first: which site, and
// an API client.
type domainTarget struct {
	r         *invocation
	client    *creght.Client
	projectID string
	siteID    string
}

func (r *invocation) domainTarget(fsName string, args []string, extra func(fs *flag.FlagSet)) (domainTarget, []string, error) {
	fs := r.flags(fsName)
	siteID, dir := siteTargetFlags(fs)
	if extra != nil {
		extra(fs)
	}
	positionals, err := parseInterspersed(fs, args)
	if err != nil {
		return domainTarget{}, nil, err
	}
	projectID, realSiteID, _, err := r.resolveSiteTarget(fs, *siteID, *dir, true)
	if err != nil {
		return domainTarget{}, nil, err
	}
	client, _, err := r.clientFromConfig()
	if err != nil {
		return domainTarget{}, nil, err
	}
	return domainTarget{r: r, client: client, projectID: projectID, siteID: realSiteID}, positionals, nil
}

// normalizeDomain accepts what people paste: a URL, a trailing dot, upper case.
func normalizeDomain(input string) (string, error) {
	d := strings.TrimSpace(strings.ToLower(input))
	d = strings.TrimPrefix(d, "https://")
	d = strings.TrimPrefix(d, "http://")
	if i := strings.IndexAny(d, "/?#"); i >= 0 {
		d = d[:i]
	}
	d = strings.TrimSuffix(d, ".")
	if d == "" {
		return "", fmt.Errorf("domain is required")
	}
	if !strings.Contains(d, ".") || strings.ContainsAny(d, " :@") {
		return "", fmt.Errorf("%q is not a domain name", input)
	}
	return d, nil
}

func oneDomainArg(cmd string, positionals []string) (string, error) {
	if len(positionals) != 1 {
		return "", fmt.Errorf("usage: creght domain %s <domain>", cmd)
	}
	return normalizeDomain(positionals[0])
}

func (t domainTarget) find(ctx context.Context, domain string) (creght.Domain, error) {
	list, err := t.client.ListDomains(ctx, t.projectID, t.siteID)
	if err != nil {
		return creght.Domain{}, err
	}
	for _, d := range list {
		if strings.EqualFold(d.Domain, domain) {
			return d, nil
		}
	}
	return creght.Domain{}, fmt.Errorf("%s is not bound to this site; see creght domain list", domain)
}

func dnsState(d creght.Domain) string {
	switch d.IsValidate {
	case 1:
		return "verified"
	case 2:
		return "not pointing here"
	default:
		return "not checked"
	}
}

func certState(d creght.Domain, now time.Time) string {
	cert, kind := d.ActiveCert()
	if cert == nil || cert.ExpiredAt.IsZero() {
		return "none"
	}
	if cert.ExpiredAt.Before(now) {
		return fmt.Sprintf("expired %s (%s)", cert.ExpiredAt.Format("2006-01-02"), kind)
	}
	return fmt.Sprintf("until %s (%s)", cert.ExpiredAt.Format("2006-01-02"), kind)
}

func runDomainList(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	var jsonOut *bool
	t, positionals, err := r.domainTarget("domain list", args, func(fs *flag.FlagSet) {
		jsonOut = fs.Bool("json", false, "output the domains as JSON")
	})
	if err != nil {
		return err
	}
	if len(positionals) != 0 {
		return fmt.Errorf("domain list takes no arguments")
	}
	list, err := t.client.ListDomains(ctx, t.projectID, t.siteID)
	if err != nil {
		return err
	}
	if *jsonOut {
		if list == nil {
			list = []creght.Domain{}
		}
		return r.printJSON(list)
	}
	site, err := t.client.GetSiteInfo(ctx, t.projectID, t.siteID)
	if err != nil {
		return err
	}
	fmt.Fprintf(r.out, "System domain: %s\n", site.FreeDomain)
	if len(list) == 0 {
		fmt.Fprintln(r.out, "No custom domains. Bind one with: creght domain add <domain>")
		return nil
	}
	fmt.Fprintln(r.out)
	tw := tabwriter.NewWriter(r.out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "DOMAIN\tPRIMARY\tDNS\tHTTPS\tNOTE")
	now := time.Now()
	exceeded := false
	for _, d := range list {
		primary := ""
		if d.Primary() {
			primary = "yes"
		}
		var notes []string
		if d.IsEnable != 1 {
			notes = append(notes, "disabled")
		}
		if d.Kind != "" {
			notes = append(notes, d.Kind)
		}
		if d.IsExceed {
			notes = append(notes, "plan has no custom domains")
			exceeded = true
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", d.Domain, primary, dnsState(d), certState(d, now), strings.Join(notes, ", "))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if exceeded {
		fmt.Fprintln(r.out, "\nThe project's plan does not include custom domains, so these domains show a notice instead of the site. Upgrade the plan in the editor.")
	}
	return nil
}

// cnameHint prints the DNS record that points a domain at the site.
func cnameHint(r *invocation, domain, target string) {
	fmt.Fprintln(r.out, "Add this DNS record at your DNS provider:")
	fmt.Fprintf(r.out, "  %s  CNAME  %s\n", domain, target)
	fmt.Fprintln(r.out, "A root domain (example.com) cannot have a CNAME at most providers; use the provider's ALIAS / ANAME / CNAME flattening, or bind www.<domain> instead.")
}

func runDomainAdd(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	var primary *bool
	t, positionals, err := r.domainTarget("domain add", args, func(fs *flag.FlagSet) {
		primary = fs.Bool("primary", false, "make it the primary domain (the system domain and other domains redirect to it)")
	})
	if err != nil {
		return err
	}
	domain, err := oneDomainArg("add", positionals)
	if err != nil {
		return err
	}
	site, err := t.client.GetSiteInfo(ctx, t.projectID, t.siteID)
	if err != nil {
		return err
	}
	if err := t.client.AddDomain(ctx, t.projectID, t.siteID, domain, *primary); err != nil {
		return err
	}
	fmt.Fprintf(r.out, "Bound %s to the site.\n", domain)
	d, err := t.find(ctx, domain)
	if err != nil {
		return err
	}
	if d.IsExceed {
		fmt.Fprintln(r.out, "Note: the project's plan does not include custom domains, so the domain shows a notice instead of the site until the plan is upgraded.")
	}
	return t.verifyAndCertify(ctx, d, site.FreeDomain, true)
}

// verifyAndCertify checks the domain's DNS and, once it points at the site,
// requests a certificate when the domain has no usable one yet. quietOnDNS
// suppresses the backend's diagnosis on a domain just bound, where DNS not
// being ready is expected rather than a problem.
func (t domainTarget) verifyAndCertify(ctx context.Context, d creght.Domain, target string, quietOnDNS bool) error {
	r := t.r
	v, err := t.client.ValidateDomain(ctx, t.projectID, t.siteID, d.Domain)
	if err != nil {
		return err
	}
	if v.Status != "ok" {
		fmt.Fprintln(r.out)
		if !quietOnDNS && v.ErrorMsg != "" {
			fmt.Fprintf(r.out, "DNS: not pointing at the site yet. %s\n\n", v.ErrorMsg)
		}
		cnameHint(r, d.Domain, target)
		fmt.Fprintf(r.out, "\nDNS changes can take a few minutes to spread. Then run: creght domain status %s\n", d.Domain)
		return nil
	}
	fmt.Fprintln(r.out, "DNS: verified, the domain points at the site.")
	if cert, _ := d.ActiveCert(); cert != nil && !cert.ExpiredAt.IsZero() && !d.CanUseAutoCert {
		fmt.Fprintf(r.out, "HTTPS: certificate valid %s.\n", certState(d, time.Now()))
		return nil
	}
	fmt.Fprintln(r.out, "HTTPS: requesting a Let's Encrypt certificate (this can take a minute)...")
	if err := t.client.RequestDomainCert(ctx, t.projectID, t.siteID, d.ID); err != nil {
		return fmt.Errorf("request certificate: %w\nRetry with: creght domain ssl %s", err, d.Domain)
	}
	fmt.Fprintf(r.out, "HTTPS: certificate issued. https://%s is ready.\n", d.Domain)
	return nil
}

// domainStatus is status --json: the record to add plus the live check.
type domainStatus struct {
	Domain     creght.Domain           `json:"domain"`
	CNAME      domainRecord            `json:"cname"`
	Validation creght.DomainValidation `json:"validation"`
}

type domainRecord struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value string `json:"value"`
}

func runDomainStatus(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	var jsonOut *bool
	t, positionals, err := r.domainTarget("domain status", args, func(fs *flag.FlagSet) {
		jsonOut = fs.Bool("json", false, "output the status as JSON")
	})
	if err != nil {
		return err
	}
	domain, err := oneDomainArg("status", positionals)
	if err != nil {
		return err
	}
	if _, err := t.find(ctx, domain); err != nil {
		return err
	}
	site, err := t.client.GetSiteInfo(ctx, t.projectID, t.siteID)
	if err != nil {
		return err
	}
	v, err := t.client.ValidateDomain(ctx, t.projectID, t.siteID, domain)
	if err != nil {
		return err
	}
	// Read again after the check: it records the result on the domain.
	d, err := t.find(ctx, domain)
	if err != nil {
		return err
	}
	if *jsonOut {
		return r.printJSON(domainStatus{
			Domain:     d,
			CNAME:      domainRecord{Name: d.Domain, Type: "CNAME", Value: site.FreeDomain},
			Validation: v,
		})
	}

	fmt.Fprintf(r.out, "Domain:   %s\n", d.Domain)
	fmt.Fprintf(r.out, "Record:   %s  CNAME  %s\n", d.Domain, site.FreeDomain)
	if v.Status == "ok" {
		fmt.Fprintln(r.out, "DNS:      verified, the domain points at the site")
	} else {
		fmt.Fprintln(r.out, "DNS:      not pointing at the site")
		if v.ErrorMsg != "" {
			fmt.Fprintf(r.out, "          %s\n", v.ErrorMsg)
		}
	}
	fmt.Fprintf(r.out, "HTTPS:    %s\n", certState(d, time.Now()))
	if d.SSLConfig.LastError != "" {
		fmt.Fprintf(r.out, "          last attempt failed: %s\n", d.SSLConfig.LastError)
	}
	primary := "no"
	if d.Primary() {
		primary = "yes"
	}
	fmt.Fprintf(r.out, "Primary:  %s\n", primary)
	if d.IsExceed {
		fmt.Fprintln(r.out, "Plan:     the project's plan does not include custom domains; the domain shows a notice instead of the site")
	}

	switch {
	case v.Status != "ok":
		fmt.Fprintln(r.out)
		cnameHint(r, d.Domain, site.FreeDomain)
	case d.CanUseAutoCert:
		fmt.Fprintf(r.out, "\nNext: get an HTTPS certificate with creght domain ssl %s\n", d.Domain)
	}
	return nil
}

func runDomainSSL(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	t, positionals, err := r.domainTarget("domain ssl", args, nil)
	if err != nil {
		return err
	}
	domain, err := oneDomainArg("ssl", positionals)
	if err != nil {
		return err
	}
	d, err := t.find(ctx, domain)
	if err != nil {
		return err
	}
	fmt.Fprintf(r.out, "Requesting a Let's Encrypt certificate for %s (this can take a minute)...\n", d.Domain)
	if err := t.client.RequestDomainCert(ctx, t.projectID, t.siteID, d.ID); err != nil {
		return err
	}
	d, err = t.find(ctx, domain)
	if err != nil {
		return err
	}
	fmt.Fprintf(r.out, "Certificate issued: %s\n", certState(d, time.Now()))
	return nil
}

func runDomainPrimary(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	var unset *bool
	t, positionals, err := r.domainTarget("domain primary", args, func(fs *flag.FlagSet) {
		unset = fs.Bool("unset", false, "stop the domain being the primary domain")
	})
	if err != nil {
		return err
	}
	domain, err := oneDomainArg("primary", positionals)
	if err != nil {
		return err
	}
	d, err := t.find(ctx, domain)
	if err != nil {
		return err
	}
	if err := t.client.SetDomainPrimary(ctx, t.projectID, t.siteID, d.ID, !*unset); err != nil {
		return err
	}
	if *unset {
		fmt.Fprintf(r.out, "%s is no longer the primary domain.\n", d.Domain)
	} else {
		fmt.Fprintf(r.out, "%s is now the primary domain; the system domain and other domains redirect to it.\n", d.Domain)
	}
	return nil
}

func runDomainRemove(ctx context.Context, args []string) error {
	r := invocationFor(ctx)
	var yes *bool
	t, positionals, err := r.domainTarget("domain remove", args, func(fs *flag.FlagSet) {
		yes = fs.Bool("yes", false, "skip the confirmation prompt")
	})
	if err != nil {
		return err
	}
	domain, err := oneDomainArg("remove", positionals)
	if err != nil {
		return err
	}
	d, err := t.find(ctx, domain)
	if err != nil {
		return err
	}
	if !*yes {
		if !stdinIsTerminal() {
			return fmt.Errorf("removing %s takes the site off that domain; pass --yes to confirm", d.Domain)
		}
		fmt.Fprintf(r.out, "Remove %s? The site stops being served on it right away. [y/N] ", d.Domain)
		var answer string
		_, _ = fmt.Scanln(&answer)
		if !strings.EqualFold(strings.TrimSpace(answer), "y") {
			fmt.Fprintln(r.out, "Aborted.")
			return nil
		}
	}
	if err := t.client.RemoveDomain(ctx, t.projectID, t.siteID, d.Domain); err != nil {
		return err
	}
	fmt.Fprintf(r.out, "Removed %s. You can delete its DNS record now.\n", d.Domain)
	return nil
}

package scan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// CloudFlaw is something in a cloud account that a stranger could use.
type CloudFlaw struct {
	Kind, Level, Name, Fix, At, Text string
	CWE                              int
}

type Cloud struct {
	Account string
	Place   string // the region that was looked at
	Asked   int
	Refused []string // questions the account did not answer
	Flaws   []CloudFlaw
}

// Tool runs the command line tool of a cloud. It is the person's own, already signed in: Revlock never sees the keys.
type Tool func(ctx context.Context, name string, args ...string) ([]byte, error)

// Clouds are the accounts that can be looked at, by the tool they need.
var Clouds = map[string]string{"aws": "aws", "google": "gcloud", "azure": "az"}

type asker struct {
	Cloud
	run  Tool
	name string
	mu   sync.Mutex
}

// ask sends one question. Only commands that read are let through, whoever changes the code below.
func (a *asker) ask(ctx context.Context, what string, into any, args ...string) error {
	ok := slices.ContainsFunc(args, func(s string) bool {
		return s == "list" || s == "show" || s == "describe" || strings.HasPrefix(s, "describe-") || strings.HasPrefix(s, "list-") || strings.HasPrefix(s, "get-")
	})
	if !ok {
		return errors.New("this question could change something, so it is not asked")
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	b, err := a.run(ctx, a.name, args...)
	if err == nil && len(strings.TrimSpace(string(b))) > 0 {
		err = json.Unmarshal(b, into)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Asked++
	if err != nil && what != "" {
		a.Refused = append(a.Refused, what)
	}
	return err
}

func (a *asker) add(level, kind, name, fix, at, text string, cwe int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Flaws = append(a.Flaws, CloudFlaw{kind, level, name, fix, at, text, cwe})
}

func both(l ...func()) {
	var wg sync.WaitGroup
	for _, f := range l {
		wg.Go(f)
	}
	wg.Wait()
}

func each[T any](l []T, f func(T)) {
	var wg sync.WaitGroup
	gate := make(chan struct{}, 6)
	for _, x := range l {
		gate <- struct{}{}
		wg.Go(func() { f(x); <-gate })
	}
	wg.Wait()
}

func LookAtCloud(ctx context.Context, which string, run Tool) (*Cloud, error) {
	a := &asker{run: run, name: Clouds[which]}
	var err error
	switch which {
	case "aws":
		err = a.aws(ctx)
	case "google":
		err = a.google(ctx)
	case "azure":
		err = a.azure(ctx)
	default:
		err = fmt.Errorf("choose aws, google or azure")
	}
	if err != nil {
		return nil, err
	}
	slices.Sort(a.Refused)
	a.Refused = slices.Compact(a.Refused)
	slices.SortFunc(a.Flaws, func(x, y CloudFlaw) int { return strings.Compare(x.Level+x.Kind+x.At, y.Level+y.Kind+y.At) })
	return &a.Cloud, nil
}

// openPort judges what the whole internet may knock at.
func (a *asker) openPort(at string, from, to int) {
	if from < 0 || from == 0 && to >= 65535 {
		a.add("sure", "openall", "Everything behind this rule can be reached from the internet", "Let in only the ports and addresses that are needed.", at, "All ports, from every address", 284)
		return
	}
	for p, n := range ports {
		var x int
		fmt.Sscan(p, &x)
		if x >= from && x <= to {
			a.add("sure", "opendata", "A database can be reached from the internet", "Let in only the servers that use it.", at, n+", port "+p, 668)
			return
		}
	}
	for p, n := range map[int]string{22: "SSH", 3389: "Remote Desktop"} {
		if p >= from && p <= to {
			a.add("look", "openport", "The whole internet may knock at the way in for administrators", "Let in only your own address, or use the way in of the cloud itself.", at, fmt.Sprintf("%s, port %d", n, p), 284)
			return
		}
	}
}

func isOpen(s string) bool { return s == "0.0.0.0/0" || s == "::/0" || s == "*" || s == "Internet" }

func (a *asker) aws(ctx context.Context) error {
	q := func(what string, into any, args ...string) error {
		return a.ask(ctx, what, into, append(args, "--output", "json", "--no-cli-pager")...)
	}
	var me struct{ Account string }
	if err := q("", &me, "sts", "get-caller-identity"); err != nil || me.Account == "" {
		return fmt.Errorf("the aws tool is not signed in. Run aws login or aws sso login in a terminal, then look again")
	}
	a.Account = me.Account
	if b, err := a.run(ctx, a.name, "configure", "get", "region"); err == nil {
		a.Place = strings.TrimSpace(string(b))
	}
	both(func() {
		var x struct{ SummaryMap map[string]int }
		if q("the account", &x, "iam", "get-account-summary") != nil {
			return
		}
		if x.SummaryMap["AccountMFAEnabled"] == 0 {
			a.add("sure", "rootmfa", "The main account has no second step at sign-in", "Sign in as root and turn on MFA under Security credentials.", "root", "MFA is off", 308)
		}
		if x.SummaryMap["AccountAccessKeysPresent"] > 0 {
			a.add("sure", "rootkey", "The main account has a key that can do everything", "Delete the key of root and use an account with fewer rights.", "root", "An access key exists", 250)
		}
	}, func() {
		var x struct{ Users []struct{ UserName string } }
		if q("the users", &x, "iam", "list-users") != nil {
			return
		}
		each(x.Users[:min(len(x.Users), 200)], func(u struct{ UserName string }) {
			var k struct {
				AccessKeyMetadata []struct {
					Status     string
					CreateDate time.Time
				}
			}
			if q("the keys of users", &k, "iam", "list-access-keys", "--user-name="+u.UserName) == nil {
				for _, x := range k.AccessKeyMetadata {
					if d := int(time.Since(x.CreateDate).Hours() / 24); x.Status == "Active" && d > 90 {
						a.add("look", "oldkey", "An old key still works", "Make a new key, put it where the old one is used, then delete the old one.", "user "+u.UserName, fmt.Sprintf("Made %d days ago", d), 324)
					}
				}
			}
			var p struct{ AttachedPolicies []struct{ PolicyName string } }
			if q("the rights of users", &p, "iam", "list-attached-user-policies", "--user-name="+u.UserName) == nil {
				for _, x := range p.AttachedPolicies {
					if x.PolicyName == "AdministratorAccess" {
						a.add("look", "anyright", "This account may do everything", "Give it only the rights it needs.", "user "+u.UserName, x.PolicyName, 250)
					}
				}
			}
		})
	}, func() {
		var x struct{ Buckets []struct{ Name string } }
		if q("the storage", &x, "s3api", "list-buckets") != nil {
			return
		}
		each(x.Buckets[:min(len(x.Buckets), 200)], func(b struct{ Name string }) {
			var block struct {
				PublicAccessBlockConfiguration struct{ BlockPublicAcls, IgnorePublicAcls, BlockPublicPolicy, RestrictPublicBuckets bool }
			}
			c := &block.PublicAccessBlockConfiguration
			if q("", &block, "s3api", "get-public-access-block", "--bucket="+b.Name) == nil && c.IgnorePublicAcls && c.RestrictPublicBuckets {
				return
			}
			open := ""
			var st struct{ PolicyStatus struct{ IsPublic bool } }
			if !c.RestrictPublicBuckets && q("", &st, "s3api", "get-bucket-policy-status", "--bucket="+b.Name) == nil && st.PolicyStatus.IsPublic {
				open = "The policy lets everybody in"
			}
			var acl struct {
				Grants []struct {
					Grantee    struct{ URI string }
					Permission string
				}
			}
			if !c.IgnorePublicAcls && q("the rights on storage", &acl, "s3api", "get-bucket-acl", "--bucket="+b.Name) == nil {
				for _, g := range acl.Grants {
					if strings.HasSuffix(g.Grantee.URI, "/AllUsers") || strings.HasSuffix(g.Grantee.URI, "/AuthenticatedUsers") {
						open = "Everybody: " + g.Permission
					}
				}
			}
			if open != "" {
				a.add("sure", "publicstore", "Everybody can read this storage", "Turn on Block public access, and hand out links that run out.", "s3://"+b.Name, open, 732)
			}
		})
	}, func() {
		var x struct {
			SecurityGroups []struct {
				GroupId, GroupName string
				IpPermissions      []struct {
					IpProtocol string
					FromPort   *int
					ToPort     *int
					IpRanges   []struct{ CidrIp string }
					Ipv6Ranges []struct{ CidrIpv6 string }
				}
			}
		}
		if q("the firewall rules", &x, "ec2", "describe-security-groups") != nil {
			return
		}
		for _, g := range x.SecurityGroups {
			for _, p := range g.IpPermissions {
				open := false
				for _, r := range p.IpRanges {
					open = open || isOpen(r.CidrIp)
				}
				for _, r := range p.Ipv6Ranges {
					open = open || isOpen(r.CidrIpv6)
				}
				if open && (p.IpProtocol == "-1" || p.IpProtocol == "tcp") {
					from, to := -1, -1
					if p.FromPort != nil && p.ToPort != nil && p.IpProtocol == "tcp" {
						from, to = *p.FromPort, *p.ToPort
					}
					a.openPort(g.GroupId+" ("+g.GroupName+")", from, to)
				}
			}
		}
	}, func() {
		var x struct {
			Reservations []struct {
				Instances []struct {
					InstanceId      string
					State           struct{ Name string }
					MetadataOptions struct{ HttpTokens, HttpEndpoint string }
				}
			}
		}
		if q("the servers", &x, "ec2", "describe-instances") != nil {
			return
		}
		for _, r := range x.Reservations {
			for _, i := range r.Instances {
				if i.State.Name != "terminated" && i.MetadataOptions.HttpTokens == "optional" && i.MetadataOptions.HttpEndpoint != "disabled" {
					a.add("look", "metadata", "A hole in the app can hand out the keys of the server", "Set the metadata service to IMDSv2 only.", i.InstanceId, "HttpTokens: optional", 918)
				}
			}
		}
	}, func() {
		var x struct {
			DBInstances []struct {
				DBInstanceIdentifier                 string
				PubliclyAccessible, StorageEncrypted bool
			}
		}
		if q("the databases", &x, "rds", "describe-db-instances") != nil {
			return
		}
		for _, d := range x.DBInstances {
			if d.PubliclyAccessible {
				a.add("sure", "publicdb", "The database has an address on the internet", "Turn off public access and connect from inside the network.", d.DBInstanceIdentifier, "PubliclyAccessible: true", 668)
			}
			if !d.StorageEncrypted {
				a.add("look", "plaindisk", "Data lies on the disk unencrypted", "Copy the database into an encrypted one.", d.DBInstanceIdentifier, "StorageEncrypted: false", 311)
			}
		}
	}, func() {
		var x struct{ Volumes []struct{ VolumeId string } }
		if q("the disks", &x, "ec2", "describe-volumes", "--filters", "Name=encrypted,Values=false") == nil && len(x.Volumes) > 0 {
			a.add("look", "plaindisk", "Data lies on the disk unencrypted", "Turn on encryption by default for new disks, and copy the old ones.", x.Volumes[0].VolumeId, fmt.Sprintf("%d disks", len(x.Volumes)), 311)
		}
	}, func() {
		var x struct {
			TrailList []struct{ Name string } `json:"trailList"`
		}
		if q("the log of the account", &x, "cloudtrail", "describe-trails") == nil && len(x.TrailList) == 0 {
			a.add("look", "nolog", "Nobody could tell later who did what in the account", "Make a trail in CloudTrail for all regions. The first one is free.", "CloudTrail", "There is no trail", 778)
		}
	})
	return nil
}

func (a *asker) google(ctx context.Context) error {
	b, err := a.run(ctx, a.name, "config", "get-value", "project")
	p := strings.TrimSpace(string(b))
	if err != nil || p == "" || p == "(unset)" {
		return fmt.Errorf("the gcloud tool has no project. Run gcloud auth login and gcloud config set project in a terminal, then look again")
	}
	a.Account = p
	q := func(what string, into any, args ...string) error {
		return a.ask(ctx, what, into, append(args, "--format=json", "--quiet", "--project="+p)...)
	}
	type policy struct {
		Bindings []struct {
			Role    string
			Members []string
		}
	}
	all := func(m string) bool { return m == "allUsers" || m == "allAuthenticatedUsers" }
	both(func() {
		var x policy
		if a.ask(ctx, "the rights in the project", &x, "projects", "get-iam-policy", p, "--format=json", "--quiet") != nil {
			return
		}
		for _, b := range x.Bindings {
			for _, m := range b.Members {
				if all(m) {
					a.add("sure", "openpolicy", "Everybody has rights in this project", "Take the role away from "+m+".", p, b.Role, 862)
				} else if strings.HasPrefix(m, "serviceAccount:") && (b.Role == "roles/owner" || b.Role == "roles/editor") {
					a.add("look", "anyright", "This account may do everything", "Give it only the roles it needs.", strings.TrimPrefix(m, "serviceAccount:"), b.Role, 250)
				}
			}
		}
	}, func() {
		var x []struct {
			Name, Direction string
			Disabled        bool
			SourceRanges    []string
			Allowed         []struct {
				IPProtocol string
				Ports      []string
			}
		}
		if q("the firewall rules", &x, "compute", "firewall-rules", "list") != nil {
			return
		}
		for _, r := range x {
			if r.Disabled || r.Direction == "EGRESS" || !slices.ContainsFunc(r.SourceRanges, isOpen) {
				continue
			}
			for _, l := range r.Allowed {
				if l.IPProtocol == "all" || l.IPProtocol == "tcp" && len(l.Ports) == 0 {
					a.openPort(r.Name, -1, -1)
				} else if l.IPProtocol == "tcp" {
					for _, s := range l.Ports {
						a.openPort(portRange(r.Name, s))
					}
				}
			}
		}
	}, func() {
		var x []struct{ Name string }
		if q("the storage", &x, "storage", "buckets", "list") != nil {
			return
		}
		each(x[:min(len(x), 200)], func(b struct{ Name string }) {
			var y policy
			if a.ask(ctx, "the rights on storage", &y, "storage", "buckets", "get-iam-policy", "gs://"+b.Name, "--format=json", "--quiet") != nil {
				return
			}
			for _, r := range y.Bindings {
				if slices.ContainsFunc(r.Members, all) {
					a.add("sure", "publicstore", "Everybody can read this storage", "Take allUsers out, and hand out links that run out.", "gs://"+b.Name, r.Role, 732)
					return
				}
			}
		})
	}, func() {
		var x []struct {
			Name     string
			Settings struct {
				IPConfiguration struct {
					AuthorizedNetworks []struct{ Value string }
					SslMode            string
				}
			}
		}
		if q("the databases", &x, "sql", "instances", "list") != nil {
			return
		}
		for _, d := range x {
			for _, n := range d.Settings.IPConfiguration.AuthorizedNetworks {
				if isOpen(n.Value) {
					a.add("sure", "publicdb", "The database lets in the whole internet", "Take 0.0.0.0/0 out of the allowed networks.", d.Name, n.Value, 668)
				}
			}
		}
	})
	return nil
}

func portRange(at, s string) (string, int, int) {
	var f, t int
	if n, _ := fmt.Sscanf(s, "%d-%d", &f, &t); n < 2 {
		t = f
	}
	return at, f, t
}

func (a *asker) azure(ctx context.Context) error {
	var me struct{ ID, Name string }
	q := func(what string, into any, args ...string) error {
		return a.ask(ctx, what, into, append(args, "--output", "json", "--only-show-errors")...)
	}
	if q("", &me, "account", "show") != nil || me.ID == "" {
		return fmt.Errorf("the az tool is not signed in. Run az login in a terminal, then look again")
	}
	a.Account = me.Name
	both(func() {
		var x []struct {
			Name                                          string
			AllowBlobPublicAccess, EnableHttpsTrafficOnly *bool
			MinimumTlsVersion                             string
		}
		if q("the storage", &x, "storage", "account", "list") != nil {
			return
		}
		for _, s := range x {
			if s.AllowBlobPublicAccess != nil && *s.AllowBlobPublicAccess {
				a.add("look", "publicstore", "This storage may have folders that everybody can read", "Turn off public access to blobs for the whole account.", s.Name, "allowBlobPublicAccess: true", 732)
			}
			if s.EnableHttpsTrafficOnly != nil && !*s.EnableHttpsTrafficOnly {
				a.add("sure", "plainway", "Data can be fetched without encryption", "Turn on Secure transfer required.", s.Name, "enableHttpsTrafficOnly: false", 319)
			}
			if s.MinimumTlsVersion == "TLS1_0" || s.MinimumTlsVersion == "TLS1_1" {
				a.add("look", "oldtls", "Old encryption that can be broken", "Allow only TLS 1.2 and newer.", s.Name, s.MinimumTlsVersion, 326)
			}
		}
	}, func() {
		var x []struct {
			Name          string
			SecurityRules []struct {
				Name, Access, Direction, Protocol            string
				SourceAddressPrefix, DestinationPortRange    string
				SourceAddressPrefixes, DestinationPortRanges []string
			}
		}
		if q("the firewall rules", &x, "network", "nsg", "list") != nil {
			return
		}
		for _, g := range x {
			for _, r := range g.SecurityRules {
				if r.Access != "Allow" || r.Direction != "Inbound" || strings.EqualFold(r.Protocol, "udp") || strings.EqualFold(r.Protocol, "icmp") || !slices.ContainsFunc(append(r.SourceAddressPrefixes, r.SourceAddressPrefix), isOpen) {
					continue
				}
				for _, p := range append(r.DestinationPortRanges, r.DestinationPortRange) {
					if p == "*" {
						a.openPort(g.Name+"/"+r.Name, -1, -1)
					} else if p != "" {
						a.openPort(portRange(g.Name+"/"+r.Name, p))
					}
				}
			}
		}
	}, func() {
		var x []struct{ Name, ResourceGroup string }
		if q("the databases", &x, "sql", "server", "list") != nil {
			return
		}
		each(x[:min(len(x), 100)], func(s struct{ Name, ResourceGroup string }) {
			var y []struct{ Name, StartIpAddress, EndIpAddress string }
			if q("the firewall of databases", &y, "sql", "server", "firewall-rule", "list", "--server="+s.Name, "--resource-group="+s.ResourceGroup) != nil {
				return
			}
			for _, r := range y {
				if r.StartIpAddress == "0.0.0.0" && r.EndIpAddress == "255.255.255.255" {
					a.add("sure", "publicdb", "The database lets in the whole internet", "Delete this rule and let in only the servers that use it.", s.Name, r.Name, 668)
				}
			}
		})
	}, func() {
		var x []struct {
			PrincipalName, PrincipalType, RoleDefinitionName string
		}
		if q("the rights in the account", &x, "role", "assignment", "list", "--scope=/subscriptions/"+url.PathEscape(me.ID)) != nil {
			return
		}
		for _, r := range x {
			if r.PrincipalType == "ServicePrincipal" && r.RoleDefinitionName == "Owner" {
				a.add("look", "anyright", "This account may do everything", "Give it only the roles it needs.", r.PrincipalName, r.RoleDefinitionName, 250)
			}
		}
	})
	return nil
}

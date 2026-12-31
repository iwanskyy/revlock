package flaws

import (
	"regexp"
	"strconv"
	"strings"
)

// The templates that set up a cloud account: CloudFormation and SAM for AWS, ARM and Bicep for Azure. All of them are
// lines of names and values, in YAML, JSON or Bicep, so one reader does for them.

var cfnRe = regexp.MustCompile(`AWSTemplateFormatVersion|AWS::Serverless|["']?Type["']?\s*:\s*["']?AWS::`)

func isCloudForm(s string) bool { return cfnRe.MatchString(s) }

func isARM(s string) bool { return strings.Contains(s, "deploymentTemplate.json") }

type setting struct {
	n, in   int
	key, at string // the name in small letters, and the value without quotes
	item    bool   // it begins a new entry of a list
}

func settingsOf(s string) (out []setting) {
	for _, x := range lines(s) {
		t := x.s
		item := strings.HasPrefix(t, "- ") || t == "-" || strings.HasPrefix(t, "{")
		t = strings.TrimLeft(t, "-{[ \t")
		k, v, ok := strings.Cut(t, ":")
		if !ok {
			out = append(out, setting{n: x.n, in: x.in, at: strings.Trim(t, `"', ]}`), item: item})
			continue
		}
		out = append(out, setting{x.n, x.in, strings.ToLower(strings.Trim(k, `"' `)), strings.Trim(strings.TrimSpace(v), `"', {[]}`), item})
	}
	return
}

var openTo = map[string]bool{"0.0.0.0/0": true, "::/0": true, "*": true, "internet": true, "any": true}

// rules reads the doors in a firewall: every entry says from where, and to which port.
type door struct {
	from, to, line int
	open, out      bool
}

func (d door) level() string {
	if !d.open || d.out || d.line == 0 {
		return ""
	}
	if d.from == 0 && (d.to == 0 || d.to == 65535) || d.from < 0 {
		return "sure"
	}
	for _, p := range []int{22, 3389, 5432, 3306, 6379, 27017, 9200, 1433, 23, 445} {
		if p >= d.from && p <= d.to {
			return "sure"
		}
	}
	if d.from == 80 || d.from == 443 {
		return ""
	}
	return "look"
}

func template(f File, s string, add adder) {
	l := settingsOf(s)
	var d door
	d.from = -2
	flush := func() {
		if lv := d.level(); lv != "" && d.from != -2 {
			add(f, "openport", d.line, lv)
		}
		d = door{from: -2}
	}
	section, anyAction := "", 0
	for _, x := range l {
		if x.item {
			flush()
		}
		v := strings.ToLower(x.at)
		switch {
		case strings.Contains(x.key, "egress"):
			section = "out"
		case strings.Contains(x.key, "ingress"):
			section = "in"
		case x.key == "resources" || x.key == "type" && strings.HasPrefix(x.at, "AWS::"):
			section = ""
		}
		port := func() int {
			if v == "*" {
				return -1
			}
			a, _, _ := strings.Cut(v, "-")
			n, err := strconv.Atoi(a)
			if err != nil {
				return -2
			}
			return n
		}
		switch x.key {
		case "fromport":
			d.from = port()
		case "toport":
			d.to = port()
		case "destinationportrange":
			d.from = port()
			if _, b, ok := strings.Cut(v, "-"); ok {
				d.to, _ = strconv.Atoi(b)
			} else {
				d.to = max(d.from, 0)
			}
		case "cidrip", "cidripv6", "sourceaddressprefix":
			if openTo[v] {
				d.open, d.line = true, x.n
				d.out = d.out || section == "out"
			}
		case "ipprotocol", "protocol":
			if (v == "-1" || v == "*") && d.from == -2 {
				d.from, d.to = 0, 0 // every port
			}
		case "direction":
			d.out = d.out || v == "outbound"
		case "access":
			if v == "deny" {
				d.out = true
			}
		case "accesscontrol":
			if strings.HasPrefix(v, "publicread") {
				add(f, "publicstore", x.n, "sure")
			}
		case "blockpublicacls", "blockpublicpolicy", "ignorepublicacls", "restrictpublicbuckets":
			if v == "false" {
				add(f, "publicstore", x.n, "look")
			}
		case "allowblobpublicaccess":
			if v == "true" {
				add(f, "publicstore", x.n, "look")
			}
		case "publicaccess":
			if v == "blob" || v == "container" {
				add(f, "publicstore", x.n, "sure")
			}
		case "principal":
			if v == "*" {
				add(f, "publicstore", x.n, "look")
			}
		case "publiclyaccessible":
			if v == "true" {
				add(f, "publicdb", x.n, "sure")
			}
		case "publicnetworkaccess":
			if v == "enabled" {
				add(f, "publicdb", x.n, "look")
			}
		case "storageencrypted", "encrypted", "atrestencryptionenabled", "transitencryptionenabled":
			if v == "false" {
				add(f, "plaindisk", x.n, "look")
			}
		case "httptokens":
			if v == "optional" {
				add(f, "metadata", x.n, "look")
			}
		case "minimumprotocolversion", "minimumtlsversion", "minimaltlsversion", "sslpolicy", "mintlsversion":
			if v == "tlsv1" || v == "tls1_0" || v == "tls1_1" || v == "1.0" || v == "1.1" || v == "sslv3" || strings.HasSuffix(v, "_2016") || strings.Contains(v, "2016-08") {
				add(f, "oldtls", x.n, "look")
			}
		case "supportshttpstrafficonly", "httpsonly":
			if v == "false" {
				add(f, "plainwire", x.n, "look")
			}
		case "authtype":
			if v == "none" {
				add(f, "nologin", x.n, "sure")
			}
		case "privileged":
			if v == "true" {
				add(f, "privileged", x.n, "sure")
			}
		case "action":
			if v == "*" {
				anyAction = x.n
			}
		case "resource":
			if v == "*" && anyAction > 0 {
				add(f, "anyright", anyAction, "sure")
				anyAction = 0
			}
		case "":
			if v == "*" && anyAction == -1 {
				anyAction = x.n
			}
		}
	}
	flush()
}

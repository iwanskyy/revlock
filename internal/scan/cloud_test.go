package scan

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCloud(t *testing.T) {
	said := map[string]string{
		"aws sts get-caller-identity":                      `{"Account":"123"}`,
		"aws configure get region":                         "eu-central-1\n",
		"aws iam get-account-summary":                      `{"SummaryMap":{"AccountMFAEnabled":0,"AccountAccessKeysPresent":0}}`,
		"aws iam list-users":                               `{"Users":[{"UserName":"ci"}]}`,
		"aws iam list-access-keys":                         `{"AccessKeyMetadata":[{"Status":"Active","CreateDate":"2020-01-01T00:00:00+00:00"},{"Status":"Inactive","CreateDate":"2019-01-01T00:00:00+00:00"}]}`,
		"aws iam list-attached-user-policies":              `{"AttachedPolicies":[{"PolicyName":"AdministratorAccess"}]}`,
		"aws s3api list-buckets":                           `{"Buckets":[{"Name":"open"},{"Name":"shut"}]}`,
		"aws s3api get-public-access-block --bucket=shut":  `{"PublicAccessBlockConfiguration":{"BlockPublicAcls":true,"IgnorePublicAcls":true,"BlockPublicPolicy":true,"RestrictPublicBuckets":true}}`,
		"aws s3api get-bucket-policy-status --bucket=open": `{"PolicyStatus":{"IsPublic":true}}`,
		"aws s3api get-bucket-acl":                         `{"Grants":[]}`,
		"aws ec2 describe-security-groups":                 `{"SecurityGroups":[{"GroupId":"sg-1","GroupName":"db","IpPermissions":[{"IpProtocol":"tcp","FromPort":5432,"ToPort":5432,"IpRanges":[{"CidrIp":"0.0.0.0/0"}]},{"IpProtocol":"tcp","FromPort":3306,"ToPort":3306,"IpRanges":[{"CidrIp":"10.0.0.0/8"}]},{"IpProtocol":"tcp","FromPort":443,"ToPort":443,"IpRanges":[{"CidrIp":"0.0.0.0/0"}]}]}]}`,
		"aws ec2 describe-instances":                       `{"Reservations":[{"Instances":[{"InstanceId":"i-1","State":{"Name":"running"},"MetadataOptions":{"HttpTokens":"required"}}]}]}`,
		"aws rds describe-db-instances":                    `{"DBInstances":[{"DBInstanceIdentifier":"main","PubliclyAccessible":true,"StorageEncrypted":true}]}`,
		"aws cloudtrail describe-trails":                   `{"trailList":[{"Name":"all"}]}`,
		"gcloud config get-value project":                  "shop\n",
		"gcloud compute firewall-rules list":               `[{"name":"ssh","direction":"INGRESS","sourceRanges":["0.0.0.0/0"],"allowed":[{"IPProtocol":"tcp","ports":["22"]}]},{"name":"off","disabled":true,"sourceRanges":["0.0.0.0/0"],"allowed":[{"IPProtocol":"all"}]}]`,
		"gcloud projects get-iam-policy":                   `{"bindings":[{"role":"roles/editor","members":["serviceAccount:a@b","user:me@x"]}]}`,
		"gcloud storage buckets list":                      `[{"name":"pub"}]`,
		"gcloud storage buckets get-iam-policy":            `{"bindings":[{"role":"roles/storage.objectViewer","members":["allUsers"]}]}`,
		"az account show":                                  `{"id":"1","name":"Main"}`,
		"az storage account list":                          `[{"name":"s","allowBlobPublicAccess":false,"enableHttpsTrafficOnly":false,"minimumTlsVersion":"TLS1_2"}]`,
		"az network nsg list":                              `[{"name":"n","securityRules":[{"name":"all","access":"Allow","direction":"Inbound","protocol":"*","sourceAddressPrefix":"Internet","destinationPortRange":"*"}]}]`,
		"az sql server list":                               `[]`,
		"az role assignment list":                          `[]`,
	}
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		s, best := name+" "+strings.Join(args, " "), ""
		for k := range said {
			if strings.HasPrefix(s, k) && len(k) > len(best) {
				best = k
			}
		}
		if best == "" {
			return nil, errors.New("AccessDenied")
		}
		return []byte(said[best]), nil
	}
	for which, want := range map[string]string{"aws": "anyright oldkey opendata publicdb publicstore rootmfa", "google": "anyright openport publicstore", "azure": "openall plainway"} {
		c, err := LookAtCloud(context.Background(), which, run)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]int{}
		for _, f := range c.Flaws {
			m[f.Kind]++
		}
		for _, k := range strings.Fields(want) {
			if m[k] != 1 {
				t.Errorf("%s: %s %d times", which, k, m[k])
			}
			delete(m, k)
		}
		if len(m) > 0 || len(c.Refused) != map[string]int{"aws": 1, "google": 1}[which] {
			t.Errorf("%s: too much %v, refused %v", which, m, c.Refused)
		}
	}
	a := &asker{run: func(context.Context, string, ...string) ([]byte, error) { t.Error("it ran"); return nil, nil }}
	if a.ask(context.Background(), "", nil, "s3api", "delete-bucket") == nil {
		t.Error("a question that changes something")
	}
}

func rpmBlob(name, version, release, source string) []byte {
	var idx, data []byte
	for _, x := range []struct {
		tag uint32
		s   string
	}{{1000, name}, {1001, version}, {1002, release}, {1044, source}} {
		for _, n := range []uint32{x.tag, 6, uint32(len(data)), 1} {
			idx = binary.BigEndian.AppendUint32(idx, n)
		}
		data = append(append(data, x.s...), 0)
	}
	for len(data)%4 > 0 {
		data = append(data, 0)
	}
	for _, n := range []uint32{1003, 4, uint32(len(data)), 1} {
		idx = binary.BigEndian.AppendUint32(idx, n)
	}
	data = binary.BigEndian.AppendUint32(data, 1)
	h := binary.BigEndian.AppendUint32(nil, 5)
	return append(append(binary.BigEndian.AppendUint32(h, uint32(len(data))), idx...), data...)
}

func TestRPM(t *testing.T) {
	p := filepath.Join(t.TempDir(), "rpmdb.sqlite")
	db, _ := sql.Open("sqlite", p)
	db.Exec(`CREATE TABLE Packages(hnum INTEGER PRIMARY KEY, blob BLOB NOT NULL)`)
	for i, b := range [][]byte{rpmBlob("openssl-libs", "3.0.1", "1.el9", "openssl-3.0.1-1.el9.src.rpm"), {0, 0, 1}, bytes.Repeat([]byte{255}, 40)} {
		if _, err := db.Exec(`INSERT INTO Packages VALUES(?,?)`, i, b); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	b, _ := os.ReadFile(p)
	l, err := rpms(b)
	if err != nil || len(l) != 1 || l[0].Version != "1:3.0.1-1.el9" || l[0].From != "openssl" {
		t.Fatal(l, err)
	}
	if x := ofSystem(l[0], "rocky", "9.4"); len(x) != 1 || x[0].Name != "openssl" || x[0].Eco != "Rocky Linux:9" {
		t.Error(x)
	}
	if x := ofSystem(l[0], "rhel", "9.4"); len(x) != 2 || x[0].Name != "openssl-libs" {
		t.Error(x)
	}
	if _, err := rpms([]byte("nonsense")); err == nil {
		t.Error("nonsense was read")
	}
}

func TestServer(t *testing.T) {
	s, err := ReadServer([]byte("motd\n@@ os\nID=debian\nVERSION_ID=\"12\"\n@@ kernel\n6.1\n@@ dpkg\nPackage: libssl3\nStatus: install ok installed\nSource: openssl\nVersion: 3.0.1-1\n\n@@ apk\n@@ rpm\n@@ ports\nLISTEN 0 4096 0.0.0.0:6379 0.0.0.0:*\nLISTEN 0 1 127.0.0.1:5432 0.0.0.0:*\nLISTEN 0 1 [::]:22 [::]:*\n@@ ssh\nPermitRootLogin yes\nPermitRootLogin no\n@@ restart\n/var/run/reboot-required\n@@ end\n"))
	if err != nil || s.OS != "debian" || len(s.Packages) != 1 || s.Packages[0].Eco != "Debian:12" || strings.Join(s.Open, " ") != "6379 22" || !s.Root || s.Password || !s.Restart {
		t.Fatalf("%+v %v", s, err)
	}
	if _, err := ReadServer([]byte("@@ os\nID=x\n")); err == nil {
		t.Error("half an answer")
	}
	for h, ok := range map[string]bool{"web-1": true, "me@10.0.0.4": true, "-oProxyCommand=x": false, "a b": false, "me@-x": false, "a;b": false} {
		if HostName.MatchString(h) != ok {
			t.Error(h)
		}
	}
}

// Package aws holds the Guild cloud's AWS deployment: the OpenTofu configuration (*.tf), the
// scripts that set up the hosts and deploy a release, and the systemd unit. These tests parse the
// configuration and check the properties the deployment promises, since nothing here can be run
// without an AWS account.
package aws

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

// The workflow that deploys this folder, relative to it.
const workflowPath = "../../../.github/workflows/cloud-deploy.yml"

// AWS managed CloudFront policies; their ids are the same in every account.
const (
	cachingDisabled           = "4135ea2d-6df8-44a3-9df3-4b5a84be39ad"
	allViewerExceptHostHeader = "b689b0a8-53d0-40ab-baf2-68738e2966ac"
)

// config is every block of every .tf file in the folder.
type config struct {
	src       map[string][]byte // file name -> source
	resources map[string]*block // "aws_instance.service"
	data      map[string]*block // "aws_security_group.cloudfront_origin"
	variables map[string]*block
	outputs   map[string]*block
	locals    map[string]*block // local name -> the locals block that sets it
	providers []*block
	imports   []*block
}

// block is a parsed block and the source it came from, so expressions can be compared as written.
type block struct {
	*hclsyntax.Block
	src []byte
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func loadConfig(t *testing.T) config {
	t.Helper()
	files, err := filepath.Glob("*.tf")
	if err != nil || len(files) == 0 {
		t.Fatalf("no .tf files: %v", err)
	}
	c := config{src: map[string][]byte{}, resources: map[string]*block{}, data: map[string]*block{},
		variables: map[string]*block{}, outputs: map[string]*block{}, locals: map[string]*block{}}
	for _, f := range files {
		src := readFile(t, f)
		c.src[f] = src
		file, diags := hclsyntax.ParseConfig(src, f, hcl.InitialPos)
		if diags.HasErrors() {
			t.Fatalf("%s: %v", f, diags)
		}
		for _, b := range file.Body.(*hclsyntax.Body).Blocks {
			bl := &block{b, src}
			switch b.Type {
			case "resource":
				c.resources[b.Labels[0]+"."+b.Labels[1]] = bl
			case "data":
				c.data[b.Labels[0]+"."+b.Labels[1]] = bl
			case "variable":
				c.variables[b.Labels[0]] = bl
			case "output":
				c.outputs[b.Labels[0]] = bl
			case "locals":
				for name := range b.Body.Attributes {
					c.locals[name] = bl
				}
			case "provider":
				c.providers = append(c.providers, bl)
			case "import":
				c.imports = append(c.imports, bl)
			}
		}
	}
	return c
}

// resource returns the named resource ("aws_instance.service"), failing if it is missing.
func (c config) resource(t *testing.T, name string) *block {
	t.Helper()
	b, ok := c.resources[name]
	if !ok {
		t.Fatalf("no resource %s", name)
	}
	return b
}

// ofType returns the names of the resources of one type, sorted.
func (c config) ofType(typ string) []string {
	var names []string
	for name := range c.resources {
		if strings.HasPrefix(name, typ+".") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// only returns the one resource of a type, failing if there are none or several.
func (c config) only(t *testing.T, typ string) *block {
	t.Helper()
	names := c.ofType(typ)
	if len(names) != 1 {
		t.Fatalf("want exactly one %s, have %v", typ, names)
	}
	return c.resources[names[0]]
}

// attr returns an attribute's expression as written, or "" when it is not set.
func (b *block) attr(name string) string {
	a, ok := b.Body.Attributes[name]
	if !ok {
		return ""
	}
	r := a.Expr.Range()
	return strings.TrimSpace(string(b.src[r.Start.Byte:r.End.Byte]))
}

// value evaluates an attribute that holds only literals (no references).
func (b *block) value(t *testing.T, name string) cty.Value {
	t.Helper()
	a, ok := b.Body.Attributes[name]
	if !ok {
		t.Fatalf("%s has no %s", b.Type, name)
	}
	v, diags := a.Expr.Value(nil)
	if diags.HasErrors() {
		t.Fatalf("%s.%s is not a literal: %v", b.Type, name, diags)
	}
	return v
}

// strings returns a literal list attribute as strings.
func (b *block) strings(t *testing.T, name string) []string {
	t.Helper()
	var out []string
	for _, v := range b.value(t, name).AsValueSlice() {
		out = append(out, v.AsString())
	}
	return out
}

// subs returns the nested blocks of one type.
func (b *block) subs(typ string) []*block {
	var out []*block
	for _, s := range b.Body.Blocks {
		if s.Type == typ {
			out = append(out, &block{s, b.src})
		}
	}
	return out
}

// sub returns the one nested block of a type, failing if there are none or several.
func (b *block) sub(t *testing.T, typ string) *block {
	t.Helper()
	s := b.subs(typ)
	if len(s) != 1 {
		t.Fatalf("%s %v: want one %s block, have %d", b.Type, b.Labels, typ, len(s))
	}
	return s[0]
}

func TestServiceAcceptsOnlyCloudFrontOnPort8080(t *testing.T) {
	c := loadConfig(t)
	instance := c.resource(t, "aws_instance.service")
	if got := instance.attr("vpc_security_group_ids"); got != "[aws_security_group.service.id]" {
		t.Fatalf("service security groups = %s, want only aws_security_group.service", got)
	}
	group := c.resource(t, "aws_security_group.service")
	if len(group.subs("ingress")) > 0 {
		t.Fatal("the service security group has inline ingress rules; the only rule must be the CloudFront one")
	}

	var rules []string
	for _, name := range c.ofType("aws_vpc_security_group_ingress_rule") {
		if c.resources[name].attr("security_group_id") == "aws_security_group.service.id" {
			rules = append(rules, name)
		}
	}
	for _, name := range c.ofType("aws_security_group_rule") {
		if c.resources[name].attr("type") == `"ingress"` {
			t.Errorf("%s: use aws_vpc_security_group_ingress_rule so the rules stay countable", name)
		}
	}
	if len(rules) != 1 {
		t.Fatalf("ingress rules on the service group = %v, want exactly one", rules)
	}
	rule := c.resources[rules[0]]
	want := map[string]string{
		"ip_protocol":                  `"tcp"`,
		"from_port":                    "8080",
		"to_port":                      "8080",
		"referenced_security_group_id": "data.aws_security_group.cloudfront_origin.id",
	}
	for k, v := range want {
		if got := rule.attr(k); got != v {
			t.Errorf("%s.%s = %s, want %s", rules[0], k, got, v)
		}
	}
	for _, k := range []string{"cidr_ipv4", "cidr_ipv6", "prefix_list_id"} {
		if rule.attr(k) != "" {
			t.Errorf("%s sets %s; it must admit only CloudFront's group", rules[0], k)
		}
	}

	// The group is looked up only once CloudFront has created it with the VPC origin.
	lookup, ok := c.data["aws_security_group.cloudfront_origin"]
	if !ok {
		t.Fatal("no data source for CloudFront's origin security group")
	}
	if lookup.attr("depends_on") != "[aws_cloudfront_vpc_origin.service]" {
		t.Errorf("origin group lookup depends_on = %s, want the VPC origin", lookup.attr("depends_on"))
	}
	if f := lookup.sub(t, "filter"); f.attr("values") != `["CloudFront-VPCOrigins-Service-SG*"]` || lookup.attr("vpc_id") != "aws_vpc.main.id" {
		t.Errorf("origin group lookup = %v, want CloudFront's group in the VPC", lookup.Body.Attributes)
	}

	origin := c.resource(t, "aws_cloudfront_vpc_origin.service").sub(t, "vpc_origin_endpoint_config")
	if origin.attr("http_port") != "8080" || origin.attr("origin_protocol_policy") != `"http-only"` {
		t.Errorf("VPC origin = %s %s, want HTTP on 8080", origin.attr("http_port"), origin.attr("origin_protocol_policy"))
	}
	if origin.attr("arn") != "aws_instance.service.arn" {
		t.Errorf("VPC origin arn = %s, want the service instance", origin.attr("arn"))
	}
}

// ec2Description is what EC2 accepts in a security group's or rule's description; anything else
// (an apostrophe, say) fails only at apply time with InvalidParameterValue.
var ec2Description = regexp.MustCompile(`^[a-zA-Z0-9. _\-:/()#,@\[\]+=&;{}!$*]{0,255}$`)

func TestSecurityGroupDescriptionsUseEC2Characters(t *testing.T) {
	c := loadConfig(t)
	checked := 0
	check := func(where string, b *block) {
		if _, ok := b.Body.Attributes["description"]; !ok {
			return
		}
		checked++
		if d := b.value(t, "description").AsString(); !ec2Description.MatchString(d) {
			t.Errorf("%s description %q has characters EC2 rejects", where, d)
		}
	}
	for _, name := range c.ofType("aws_security_group") {
		check(name, c.resources[name])
		for _, typ := range []string{"ingress", "egress"} {
			for _, r := range c.resources[name].subs(typ) {
				check(name+" "+typ, r)
			}
		}
	}
	for _, typ := range []string{"aws_vpc_security_group_ingress_rule", "aws_vpc_security_group_egress_rule", "aws_security_group_rule"} {
		for _, name := range c.ofType(typ) {
			check(name, c.resources[name])
		}
	}
	if checked == 0 {
		t.Fatal("found no security group descriptions at all")
	}
}

func TestEC2DescriptionPattern(t *testing.T) {
	if !ec2Description.MatchString("Guild cloud service: port 8080 from the CloudFront VPC origin only") {
		t.Error("a plain description is rejected")
	}
	for _, bad := range []string{"CloudFront's VPC origin", "a \"quoted\" word", "café", strings.Repeat("a", 256)} {
		if ec2Description.MatchString(bad) {
			t.Errorf("%q is accepted", bad)
		}
	}
}

func TestNoIngressFromTheWholeInternet(t *testing.T) {
	c := loadConfig(t)
	rules := 0
	check := func(where string, b *block) {
		rules++
		for _, k := range []string{"cidr_blocks", "ipv6_cidr_blocks", "cidr_ipv4", "cidr_ipv6"} {
			if v := b.attr(k); strings.Contains(v, "0.0.0.0/0") || strings.Contains(v, "::/0") {
				t.Errorf("%s admits the whole internet: %s = %s", where, k, v)
			}
		}
		for _, k := range []string{"prefix_list_ids", "prefix_list_id"} {
			if b.attr(k) != "" {
				t.Errorf("%s admits a prefix list", where)
			}
		}
	}
	for _, name := range c.ofType("aws_security_group") {
		for _, in := range c.resources[name].subs("ingress") {
			check(name+" ingress", in)
		}
	}
	for _, name := range c.ofType("aws_vpc_security_group_ingress_rule") {
		check(name, c.resources[name])
	}
	if rules == 0 {
		t.Fatal("found no ingress rules at all")
	}
	// The NAT takes traffic only from the private subnet.
	nat := c.resource(t, "aws_security_group.nat").subs("ingress")
	if len(nat) != 1 || nat[0].attr("cidr_blocks") != "[aws_subnet.private.cidr_block]" {
		t.Errorf("NAT ingress = %v, want only the private subnet", nat)
	}
}

func TestServiceInstanceIsPrivate(t *testing.T) {
	c := loadConfig(t)
	instance := c.resource(t, "aws_instance.service")
	if instance.attr("instance_type") != `"t4g.micro"` {
		t.Errorf("service instance type = %s, want t4g.micro", instance.attr("instance_type"))
	}
	if instance.attr("associate_public_ip_address") != "false" {
		t.Errorf("service associate_public_ip_address = %s, want false", instance.attr("associate_public_ip_address"))
	}
	if instance.attr("subnet_id") != "aws_subnet.private.id" {
		t.Errorf("service subnet = %s, want the private subnet", instance.attr("subnet_id"))
	}
	for _, name := range c.ofType("aws_subnet") {
		if c.resources[name].attr("map_public_ip_on_launch") != "false" {
			t.Errorf("%s hands out public addresses", name)
		}
	}
	if eips := c.ofType("aws_eip"); len(eips) > 0 {
		t.Errorf("config has elastic IPs %v; nothing should have a fixed public address", eips)
	}

	// The subnet's routes reach the internet only through the NAT instance, never the gateway.
	var tables []string
	for _, name := range c.ofType("aws_route_table_association") {
		a := c.resources[name]
		if a.attr("subnet_id") == "aws_subnet.private.id" {
			tables = append(tables, a.attr("route_table_id"))
		}
	}
	if !slices.Equal(tables, []string{"aws_route_table.private.id"}) {
		t.Fatalf("private subnet route tables = %v, want only aws_route_table.private", tables)
	}
	routes := 0
	for _, name := range c.ofType("aws_route") {
		r := c.resources[name]
		if r.attr("route_table_id") != tables[0] {
			continue
		}
		routes++
		if r.attr("gateway_id") != "" || r.attr("nat_gateway_id") != "" {
			t.Errorf("%s sends the private subnet to a gateway", name)
		}
		if r.attr("network_interface_id") != "aws_instance.nat.primary_network_interface_id" {
			t.Errorf("%s = %s, want the NAT instance", name, r.attr("network_interface_id"))
		}
	}
	if routes != 1 {
		t.Errorf("private routes = %d, want one default route through the NAT", routes)
	}
}

func TestNatInstance(t *testing.T) {
	c := loadConfig(t)
	nat := c.resource(t, "aws_instance.nat")
	// A t4g.nano's 512 MB is too little for the dnf install in nat-setup.sh: dnf is killed, the NAT
	// never forwards, and the service host never reaches Systems Manager, so the deploy hangs.
	if nat.attr("instance_type") != `"t4g.micro"` || nat.attr("source_dest_check") != "false" {
		t.Errorf("NAT = %s %s, want a t4g.micro with the source/destination check off", nat.attr("instance_type"), nat.attr("source_dest_check"))
	}
	if got := nat.attr("user_data"); got != `file("${path.module}/nat-setup.sh")` {
		t.Errorf("NAT user_data = %s, want nat-setup.sh", got)
	}
	// User data runs only on first boot, so a fixed nat-setup.sh must replace the NAT, not be ignored.
	if nat.attr("user_data_replace_on_change") != "true" {
		t.Errorf("NAT user_data_replace_on_change = %q, want true", nat.attr("user_data_replace_on_change"))
	}
	if ignored := nat.sub(t, "lifecycle").attr("ignore_changes"); strings.Contains(ignored, "user_data") {
		t.Errorf("NAT ignore_changes = %s, must not ignore user_data", ignored)
	}
	readFile(t, "nat-setup.sh")
}

// TestNatSetupRetriesTheInstall checks that nat-setup.sh tries the dnf install again, since
// Amazon Linux can be running its own dnf at boot, and that a failed install stops the script.
func TestNatSetupRetriesTheInstall(t *testing.T) {
	script := string(readFile(t, "nat-setup.sh"))
	if !strings.Contains(script, "set -euo pipefail") {
		t.Error("nat-setup.sh must stop at the first error")
	}
	if !regexp.MustCompile(`for attempt in [0-9 ]+; do\n\tdnf install -y [^\n]*iptables-services && break`).MatchString(script) {
		t.Error("nat-setup.sh must retry the iptables-services install")
	}
}

func TestInstancesUseIMDSv2AndEncryptedDisks(t *testing.T) {
	c := loadConfig(t)
	names := c.ofType("aws_instance")
	if len(names) != 2 {
		t.Fatalf("instances = %v, want the service and the NAT", names)
	}
	for _, name := range names {
		b := c.resources[name]
		if md := b.sub(t, "metadata_options"); md.attr("http_tokens") != `"required"` {
			t.Errorf("%s http_tokens = %s, want required", name, md.attr("http_tokens"))
		}
		if root := b.sub(t, "root_block_device"); root.attr("encrypted") != "true" {
			t.Errorf("%s root disk is not encrypted", name)
		}
		if len(b.subs("ebs_block_device")) > 0 {
			t.Errorf("%s has extra disks; the data lives on the data volume", name)
		}
		// A new image must never replace an instance that holds state.
		if ig := b.sub(t, "lifecycle").attr("ignore_changes"); !strings.Contains(ig, "ami") {
			t.Errorf("%s lifecycle ignore_changes = %s, want ami", name, ig)
		}
	}
}

func TestDataVolume(t *testing.T) {
	c := loadConfig(t)
	v := c.resource(t, "aws_ebs_volume.data")
	if v.attr("encrypted") != "true" || v.attr("type") != `"gp3"` || v.attr("size") != "8" {
		t.Errorf("data volume = %s %s %s, want an encrypted 8 GB gp3", v.attr("encrypted"), v.attr("type"), v.attr("size"))
	}
	if v.attr("final_snapshot") != "true" {
		t.Error("data volume final_snapshot is not true; deleting it would lose the data")
	}
	if v.sub(t, "lifecycle").attr("prevent_destroy") != "true" {
		t.Error("data volume can be destroyed; prevent_destroy must be true")
	}
	a := c.resource(t, "aws_volume_attachment.data")
	if a.attr("instance_id") != "aws_instance.service.id" || a.attr("volume_id") != "aws_ebs_volume.data.id" {
		t.Errorf("attachment = %s on %s, want the data volume on the service", a.attr("volume_id"), a.attr("instance_id"))
	}
}

func TestSnapshotsKeepSevenDays(t *testing.T) {
	c := loadConfig(t)
	policy := c.only(t, "aws_dlm_lifecycle_policy")
	if policy.attr("state") != `"ENABLED"` {
		t.Errorf("snapshot policy state = %s", policy.attr("state"))
	}
	d := policy.sub(t, "policy_details")
	if got := d.strings(t, "resource_types"); !slices.Equal(got, []string{"VOLUME"}) {
		t.Errorf("snapshot policy resource types = %v, want VOLUME", got)
	}
	s := d.sub(t, "schedule")
	create := s.sub(t, "create_rule")
	if create.attr("interval") != "24" || create.attr("interval_unit") != `"HOURS"` {
		t.Errorf("create rule = %s %s, want every 24 hours", create.attr("interval"), create.attr("interval_unit"))
	}
	if got := s.sub(t, "retain_rule").attr("count"); got != "7" {
		t.Errorf("retain count = %s, want 7", got)
	}
	// The policy finds the data volume by its tags.
	policyTags := d.value(t, "target_tags").AsValueMap()
	if len(policyTags) == 0 {
		t.Fatal("snapshot policy targets no tags, so it would snapshot nothing")
	}
	vt := c.resource(t, "aws_ebs_volume.data").value(t, "tags").AsValueMap()
	for k, v := range policyTags {
		if got, ok := vt[k]; !ok || !got.RawEquals(v) {
			t.Errorf("snapshot policy targets tag %s=%v, which the data volume lacks", k, v.AsString())
		}
	}
}

func TestDeployBucketIsPrivateAndEncrypted(t *testing.T) {
	c := loadConfig(t)
	c.only(t, "aws_s3_bucket")
	enc := c.only(t, "aws_s3_bucket_server_side_encryption_configuration")
	if enc.sub(t, "rule").sub(t, "apply_server_side_encryption_by_default").attr("sse_algorithm") == "" {
		t.Error("bucket encryption has no algorithm")
	}
	block := c.only(t, "aws_s3_bucket_public_access_block")
	for _, k := range []string{"block_public_acls", "block_public_policy", "ignore_public_acls", "restrict_public_buckets"} {
		if block.attr(k) != "true" {
			t.Errorf("public access block %s = %s, want true", k, block.attr(k))
		}
	}
	policy := c.only(t, "aws_s3_bucket_policy").attr("policy")
	if !strings.Contains(policy, `Effect    = "Deny"`) || strings.Contains(policy, `"Allow"`) {
		t.Errorf("bucket policy must only deny (here, non-TLS requests): %s", policy)
	}
	if c.only(t, "aws_s3_bucket_ownership_controls").sub(t, "rule").attr("object_ownership") != `"BucketOwnerEnforced"` {
		t.Error("bucket ownership is not BucketOwnerEnforced")
	}
}

func TestCloudFront(t *testing.T) {
	c := loadConfig(t)
	dist := c.only(t, "aws_cloudfront_distribution")
	behavior := dist.sub(t, "default_cache_behavior")
	if v := behavior.attr("viewer_protocol_policy"); v != `"https-only"` && v != `"redirect-to-https"` {
		t.Errorf("viewer protocol policy = %s, want HTTPS", v)
	}
	if got := behavior.attr("cache_policy_id"); !strings.Contains(got, cachingDisabled) {
		t.Errorf("cache policy = %s, want CachingDisabled", got)
	}
	if got := behavior.attr("origin_request_policy_id"); !strings.Contains(got, allViewerExceptHostHeader) {
		t.Errorf("origin request policy = %s, want AllViewerExceptHostHeader (forwards Authorization)", got)
	}
	methods := behavior.strings(t, "allowed_methods")
	slices.Sort(methods)
	if all := []string{"DELETE", "GET", "HEAD", "OPTIONS", "PATCH", "POST", "PUT"}; !slices.Equal(methods, all) {
		t.Errorf("allowed methods = %v, want %v", methods, all)
	}
	if len(behavior.subs("forwarded_values")) > 0 {
		t.Error("the behavior uses legacy forwarded_values alongside the policies")
	}
	if len(behavior.subs("function_association")) > 0 || len(behavior.subs("lambda_function_association")) > 0 || len(c.ofType("aws_cloudfront_function")) > 0 {
		t.Error("nothing should rewrite requests on their way to the service")
	}

	origin := dist.sub(t, "origin")
	if origin.attr("origin_id") != behavior.attr("target_origin_id") {
		t.Errorf("the behavior targets %s, not the origin %s", behavior.attr("target_origin_id"), origin.attr("origin_id"))
	}
	vpc := origin.sub(t, "vpc_origin_config")
	if vpc.attr("vpc_origin_id") != "aws_cloudfront_vpc_origin.service.id" {
		t.Errorf("origin = %s, want the VPC origin", vpc.attr("vpc_origin_id"))
	}
	// The feed pings every 15 seconds, inside the 30-second read timeout; a completion timeout
	// would cut every feed off.
	if vpc.attr("origin_read_timeout") != "30" {
		t.Errorf("origin read timeout = %s, want 30", vpc.attr("origin_read_timeout"))
	}
	if origin.attr("response_completion_timeout") != "" {
		t.Error("the origin sets a response completion timeout, which would end the feeds")
	}

	// With a domain, the distribution takes it and its certificate, through the validation so that
	// it waits for ACM to issue it; with none, it keeps CloudFront's own certificate and name.
	if got := dist.attr("aliases"); got != `var.domain == "" ? [] : [var.domain]` {
		t.Errorf("aliases = %s, want the domain when there is one", got)
	}
	cert := dist.sub(t, "viewer_certificate")
	if len(cert.Body.Blocks) > 0 {
		t.Error("viewer_certificate has nested (dynamic) blocks; use plain conditional attributes")
	}
	for k, want := range map[string]string{
		"cloudfront_default_certificate": `var.domain == ""`,
		"acm_certificate_arn":            `var.domain == "" ? null : aws_acm_certificate_validation.domain[0].certificate_arn`,
		"ssl_support_method":             `var.domain == "" ? null : "sni-only"`,
		"minimum_protocol_version":       `var.domain == "" ? null : "TLSv1.2_2021"`,
	} {
		if got := cert.attr(k); got != want {
			t.Errorf("viewer_certificate %s = %s, want %s", k, got, want)
		}
	}
	if n := len(cert.Body.Attributes); n != 4 {
		t.Errorf("viewer_certificate has %d attributes, want the 4 checked here", n)
	}
}

func TestDomainCertificate(t *testing.T) {
	c := loadConfig(t)
	cert := c.only(t, "aws_acm_certificate")
	for k, want := range map[string]string{
		"count":             `var.domain == "" ? 0 : 1`,
		"provider":          "aws.us_east_1",
		"domain_name":       "var.domain",
		"validation_method": `"DNS"`,
	} {
		if got := cert.attr(k); got != want {
			t.Errorf("certificate %s = %s, want %s", k, got, want)
		}
	}
	if cert.sub(t, "lifecycle").attr("create_before_destroy") != "true" {
		t.Error("certificate lacks create_before_destroy; replacing it would take the domain off first")
	}
	// The apply waits for ACM, so the domain goes on in the same deploy that creates its records.
	validation := c.only(t, "aws_acm_certificate_validation")
	for k, want := range map[string]string{
		"count":                   `var.domain == "" ? 0 : 1`,
		"provider":                "aws.us_east_1",
		"certificate_arn":         "aws_acm_certificate.domain[0].arn",
		"validation_record_fqdns": "[for r in cloudflare_dns_record.domain_validation : r.name]",
	} {
		if got := validation.attr(k); got != want {
			t.Errorf("certificate validation %s = %s, want %s", k, got, want)
		}
	}
	if got := validation.sub(t, "timeouts").attr("create"); got != `"30m"` {
		t.Errorf("certificate validation create timeout = %s, want 30m, inside the deploy job's 90 minutes", got)
	}
	for name := range c.resources {
		if strings.HasPrefix(name, "aws_route53") {
			t.Errorf("unexpected %s: the domain's DNS is in Cloudflare", name)
		}
	}
	for _, name := range []string{"domain_certificate_issued", "domain_certificate_status"} {
		if _, ok := c.locals[name]; ok {
			t.Errorf("local %s is left over from waiting for the certificate by hand", name)
		}
	}

	for _, name := range []string{"public_url", "domain", "cloudfront_url"} {
		out, ok := c.outputs[name]
		if !ok {
			t.Errorf("no output %s", name)
			continue
		}
		if out.attr("description") == "" {
			t.Errorf("output %s has no description", name)
		}
	}
	for _, name := range []string{"domain_certificate_status", "domain_validation_records", "domain_cname_target"} {
		if _, ok := c.outputs[name]; ok {
			t.Errorf("output %s is left over from adding the records by hand", name)
		}
	}
	if got, want := c.outputs["public_url"].attr("value"), `var.domain == "" ? "https://${aws_cloudfront_distribution.main.domain_name}" : "https://${var.domain}"`; got != want {
		t.Errorf("public_url = %s, want %s", got, want)
	}
	if got := c.outputs["domain"].attr("value"); got != "var.domain" {
		t.Errorf("domain output = %s, want var.domain", got)
	}
	if got := c.outputs["cloudfront_url"].attr("value"); got != `"https://${aws_cloudfront_distribution.main.domain_name}"` {
		t.Errorf("cloudfront_url = %s; the health check and existing clients rely on it", got)
	}
}

func TestUsEast1ProviderAlias(t *testing.T) {
	c := loadConfig(t)
	var aliased []*block
	for _, p := range c.providers {
		if p.Labels[0] == "aws" && p.attr("alias") != "" {
			aliased = append(aliased, p)
		}
	}
	if len(aliased) != 1 {
		t.Fatalf("aliased aws providers = %d, want one", len(aliased))
	}
	p := aliased[0]
	if p.attr("alias") != `"us_east_1"` || p.attr("region") != `"us-east-1"` {
		t.Errorf("provider alias %s region %s, want us_east_1 in us-east-1 (where CloudFront takes certificates from)", p.attr("alias"), p.attr("region"))
	}
	if !strings.Contains(p.sub(t, "default_tags").attr("tags"), `app = "guild-cloud"`) {
		t.Error("the us-east-1 provider does not tag what it creates app = guild-cloud")
	}
}

// validationPattern reads the regex of a variable's validation condition can(regex("...", var.<name>)).
func validationPattern(t *testing.T, condition, name string) *regexp.Regexp {
	t.Helper()
	m := regexp.MustCompile(`^can\(regex\(("(?:[^"\\]|\\.)*"), var\.` + name + `\)\)$`).FindStringSubmatch(condition)
	if m == nil {
		t.Fatalf("%s validation = %s, want can(regex(\"...\", var.%s))", name, condition, name)
	}
	pattern, err := strconv.Unquote(m[1])
	if err != nil {
		t.Fatalf("%s pattern %s: %v", name, m[1], err)
	}
	return regexp.MustCompile(pattern)
}

func TestDomainVariable(t *testing.T) {
	c := loadConfig(t)
	v := c.variables["domain"]
	if v == nil {
		t.Fatal("no variable domain")
	}
	if v.attr("default") != `""` || v.attr("type") != "string" || v.attr("description") == "" {
		t.Errorf("domain = type %s default %s, want a described string defaulting to empty", v.attr("type"), v.attr("default"))
	}
	re := validationPattern(t, v.sub(t, "validation").attr("condition"), "domain")
	for _, good := range []string{"", "api.guild.com", "a.b.co", "my-api.example.org"} {
		if !re.MatchString(good) {
			t.Errorf("domain %q is refused", good)
		}
	}
	for _, bad := range []string{"https://api.guild.com", "api.guild.com/", "API.guild.com", "api.guild.com.", "guild", "-a.guild.com", "a-.guild.com", "a_b.guild.com", "api.guild.com:443", " api.guild.com"} {
		if re.MatchString(bad) {
			t.Errorf("domain %q is accepted", bad)
		}
	}
}

func TestCloudflareZoneVariable(t *testing.T) {
	c := loadConfig(t)
	v := c.variables["cloudflare_zone_id"]
	if v == nil {
		t.Fatal("no variable cloudflare_zone_id")
	}
	if v.attr("default") != `""` || v.attr("type") != "string" || v.attr("description") == "" {
		t.Errorf("cloudflare_zone_id = type %s default %s, want a described string defaulting to empty", v.attr("type"), v.attr("default"))
	}
	validations := v.subs("validation")
	if len(validations) != 2 {
		t.Fatalf("cloudflare_zone_id has %d validations, want its format and its need with a domain", len(validations))
	}
	re := validationPattern(t, validations[0].attr("condition"), "cloudflare_zone_id")
	for _, good := range []string{"", "0123456789abcdef0123456789abcdef"} {
		if !re.MatchString(good) {
			t.Errorf("zone id %q is refused", good)
		}
	}
	for _, bad := range []string{"0123456789ABCDEF0123456789ABCDEF", "0123456789abcdef0123456789abcde", "0123456789abcdef0123456789abcdef0", "0123456789abcdef0123456789abcdeg", " 0123456789abcdef0123456789abcdef"} {
		if re.MatchString(bad) {
			t.Errorf("zone id %q is accepted", bad)
		}
	}
	required := validations[1]
	if got, want := required.attr("condition"), `var.domain == "" || var.cloudflare_zone_id != ""`; got != want {
		t.Errorf("cloudflare_zone_id's second validation = %s, want %s", got, want)
	}
	if msg := required.attr("error_message"); !strings.Contains(msg, "GUILD_CLOUD_CLOUDFLARE_ZONE_ID") || !strings.Contains(msg, "GUILD_CLOUD_DOMAIN") {
		t.Errorf("error message %s does not name the repository variables to set", msg)
	}
}

// TestCloudflareRecords checks that OpenTofu manages exactly the domain's two records in
// Cloudflare, unproxied, and nothing else in the zone.
func TestCloudflareRecords(t *testing.T) {
	c := loadConfig(t)
	var managed []string
	for name := range c.resources {
		if strings.HasPrefix(name, "cloudflare_") {
			managed = append(managed, name)
		}
	}
	slices.Sort(managed)
	if want := []string{"cloudflare_dns_record.domain", "cloudflare_dns_record.domain_validation"}; !slices.Equal(managed, want) {
		t.Fatalf("Cloudflare resources = %v, want only %v", managed, want)
	}
	for _, name := range managed {
		r := c.resources[name]
		for k, want := range map[string]string{
			"zone_id": "var.cloudflare_zone_id",
			"proxied": "false", // proxied would break ACM's check and CloudFront's TLS
			"ttl":     "1",
		} {
			if got := r.attr(k); got != want {
				t.Errorf("%s %s = %s, want %s", name, k, got, want)
			}
		}
		if !strings.Contains(r.attr("comment"), "managed by OpenTofu") {
			t.Errorf("%s comment = %s, want it to say OpenTofu manages it", name, r.attr("comment"))
		}
	}

	host := c.resources["cloudflare_dns_record.domain"]
	for k, want := range map[string]string{
		"count":   `var.domain == "" ? 0 : 1`,
		"name":    "var.domain",
		"type":    `"CNAME"`,
		"content": "aws_cloudfront_distribution.main.domain_name",
	} {
		if got := host.attr(k); got != want {
			t.Errorf("host record %s = %s, want %s", k, got, want)
		}
	}

	// Cloudflare stores names and targets without ACM's trailing dot; with it, every plan would differ.
	validation := c.resources["cloudflare_dns_record.domain_validation"]
	for k, want := range map[string]string{
		"for_each": "{ for o in local.domain_validation_options : o.domain_name => o }",
		"name":     `trimsuffix(each.value.resource_record_name, ".")`,
		"type":     "each.value.resource_record_type",
		"content":  `trimsuffix(each.value.resource_record_value, ".")`,
	} {
		if got := validation.attr(k); got != want {
			t.Errorf("validation record %s = %s, want %s", k, got, want)
		}
	}
	options, ok := c.locals["domain_validation_options"]
	if !ok {
		t.Fatal("no local domain_validation_options")
	}
	if got, want := options.attr("domain_validation_options"), "flatten([for cert in aws_acm_certificate.domain : cert.domain_validation_options])"; got != want {
		t.Errorf("domain_validation_options = %s, want %s", got, want)
	}
}

// The Cloudflare token is a repository secret; in the configuration it would end up in the state.
func TestCloudflareProviderTakesTokenFromEnvironment(t *testing.T) {
	c := loadConfig(t)
	var cloudflare []*block
	for _, p := range c.providers {
		if p.Labels[0] == "cloudflare" {
			cloudflare = append(cloudflare, p)
		}
	}
	if len(cloudflare) != 1 {
		t.Fatalf("cloudflare providers = %d, want one", len(cloudflare))
	}
	for _, k := range []string{"api_token", "api_key", "email", "api_user_service_key"} {
		if cloudflare[0].attr(k) != "" {
			t.Errorf("the cloudflare provider sets %s; it must read CLOUDFLARE_API_TOKEN from the environment", k)
		}
	}
	if !regexp.MustCompile(`cloudflare = \{\s+source\s+= "cloudflare/cloudflare"\s+version = "~> 5\.[0-9]+"\s+\}`).Match(c.src["versions.tf"]) {
		t.Error(`versions.tf does not pin cloudflare/cloudflare at "~> 5.x"`)
	}
	lock := string(readFile(t, ".terraform.lock.hcl"))
	if !strings.Contains(lock, `provider "registry.opentofu.org/cloudflare/cloudflare" {`) {
		t.Error(".terraform.lock.hcl does not lock the cloudflare provider")
	}
}

// cloudflare_adopt.tf takes over the records the owner added by hand. It must import only those
// records, and only with a domain set, so it is harmless without one.
func TestCloudflareAdoptsOnlyTheDomainRecords(t *testing.T) {
	c := loadConfig(t)
	if _, ok := c.src["cloudflare_adopt.tf"]; !ok {
		t.Fatal("no cloudflare_adopt.tf")
	}
	targets := map[string]string{
		"cloudflare_dns_record.domain[0]":                     "domain",
		"cloudflare_dns_record.domain_validation[var.domain]": "domain_validation",
	}
	var got []string
	for _, imp := range c.imports {
		to := imp.attr("to")
		got = append(got, to)
		lookup, ok := targets[to]
		if !ok {
			t.Errorf("import to %s; only the domain's two records may be adopted", to)
			continue
		}
		// Only one of the records may exist, so each import hangs on its own lookup alone.
		if want := `toset(var.domain == "" ? [] : data.cloudflare_dns_records.` + lookup + `[0].result[*].id)`; imp.attr("for_each") != want {
			t.Errorf("import to %s for_each = %s, want %s", to, imp.attr("for_each"), want)
		}
		for other, otherLookup := range targets {
			if other != to && strings.Contains(imp.attr("for_each"), "data.cloudflare_dns_records."+otherLookup+"[") {
				t.Errorf("import to %s is guarded by %s's lookup too; it would skip or import with the wrong record", to, other)
			}
		}
		if want := `"${var.cloudflare_zone_id}/${each.value}"`; imp.attr("id") != want {
			t.Errorf("import to %s id = %s, want %s (zone/record)", to, imp.attr("id"), want)
		}
	}
	slices.Sort(got)
	if want := slices.Sorted(maps.Keys(targets)); !slices.Equal(got, want) {
		t.Errorf("imports = %v, want %v", got, want)
	}

	// The lookups read Cloudflare only with a domain, and filter only on values known at plan, so a
	// first plan (with no certificate yet) still works.
	for name, d := range c.data {
		if !strings.HasPrefix(name, "cloudflare_") {
			continue
		}
		if d.attr("count") != `var.domain == "" ? 0 : 1` || d.attr("zone_id") != "var.cloudflare_zone_id" || d.attr("type") != `"CNAME"` {
			t.Errorf("%s = count %s zone %s type %s, want a CNAME lookup in the zone only with a domain", name, d.attr("count"), d.attr("zone_id"), d.attr("type"))
		}
		for _, k := range []string{"name", "content"} {
			if strings.Contains(d.attr(k), "aws_") {
				t.Errorf("%s %s = %s depends on AWS, which is unknown at plan on a new setup", name, k, d.attr(k))
			}
		}
	}
	host, validation := c.data["cloudflare_dns_records.domain"], c.data["cloudflare_dns_records.domain_validation"]
	if host == nil || validation == nil {
		t.Fatalf("Cloudflare lookups = %v, want domain and domain_validation", slices.Sorted(maps.Keys(c.data)))
	}
	if host.attr("name") != "{ exact = var.domain }" {
		t.Errorf("host lookup name = %s, want exactly the domain", host.attr("name"))
	}
	if validation.attr("match") != `"all"` || validation.attr("name") != `{ endswith = ".${var.domain}" }` || validation.attr("content") != `{ endswith = ".acm-validations.aws" }` {
		t.Errorf("validation lookup = match %s name %s content %s, want ACM's record under the domain", validation.attr("match"), validation.attr("name"), validation.attr("content"))
	}
}

func TestBudgetIs25DollarsAMonth(t *testing.T) {
	c := loadConfig(t)
	b := c.only(t, "aws_budgets_budget")
	if b.attr("budget_type") != `"COST"` || b.attr("time_unit") != `"MONTHLY"` || b.attr("limit_amount") != `"25"` || b.attr("limit_unit") != `"USD"` {
		t.Errorf("budget = %s %s %s %s, want a monthly cost budget of 25 USD", b.attr("budget_type"), b.attr("time_unit"), b.attr("limit_amount"), b.attr("limit_unit"))
	}
	type alarm struct{ kind, threshold string }
	var alarms []alarm
	for _, n := range b.subs("notification") {
		if n.attr("threshold_type") != `"PERCENTAGE"` || n.attr("comparison_operator") != `"GREATER_THAN"` {
			t.Errorf("notification = %s %s, want a percentage above the limit", n.attr("threshold_type"), n.attr("comparison_operator"))
		}
		if n.attr("subscriber_email_addresses") != "[var.alert_email]" {
			t.Errorf("subscribers = %s, want the alert_email variable", n.attr("subscriber_email_addresses"))
		}
		alarms = append(alarms, alarm{n.attr("notification_type"), n.attr("threshold")})
	}
	if want := []alarm{{`"ACTUAL"`, "80"}, {`"FORECASTED"`, "100"}}; !slices.Equal(alarms, want) {
		t.Errorf("alarms = %v, want %v", alarms, want)
	}
	email := c.variables["alert_email"]
	if email == nil || email.attr("default") != "" || email.attr("sensitive") != "true" {
		t.Error("alert_email must be a sensitive variable with no default")
	}
}

// TestInstanceRolesAreLeastPrivilege checks the roles the instances run with: AWS's Systems
// Manager core policy, plus only named actions on named resources.
func TestInstanceRolesAreLeastPrivilege(t *testing.T) {
	c := loadConfig(t)
	for _, role := range []string{"nat", "service"} {
		var managed []string
		for _, name := range c.ofType("aws_iam_role_policy_attachment") {
			a := c.resources[name]
			if a.attr("role") == "aws_iam_role."+role+".name" {
				managed = append(managed, a.attr("policy_arn"))
			}
		}
		want := `"arn:${data.aws_partition.current.partition}:iam::aws:policy/AmazonSSMManagedInstanceCore"`
		if !slices.Equal(managed, []string{want}) {
			t.Errorf("%s role managed policies = %v, want only AmazonSSMManagedInstanceCore", role, managed)
		}
	}
	for _, name := range c.ofType("aws_iam_user_policy") {
		t.Errorf("unexpected %s", name)
	}
	// The NAT has no inline policy; the service host may read its releases and nothing else.
	var inline []string
	for _, name := range c.ofType("aws_iam_role_policy") {
		inline = append(inline, name)
		if c.resources[name].attr("role") == "aws_iam_role.nat.id" {
			t.Errorf("%s gives the NAT role an inline policy", name)
		}
		for _, problem := range policyProblems(c.resources[name].attr("policy")) {
			t.Errorf("%s: %s", name, problem)
		}
	}
	if !slices.Equal(inline, []string{"aws_iam_role_policy.service_read_releases"}) {
		t.Fatalf("inline role policies = %v, want only the service's", inline)
	}
	policy := c.resources[inline[0]].attr("policy")
	for _, want := range []string{`Action   = "s3:GetObject"`, `Resource = "${aws_s3_bucket.deploy.arn}/releases/*"`} {
		if !strings.Contains(policy, want) {
			t.Errorf("service policy lacks %s: %s", want, policy)
		}
	}
}

var (
	actionLine   = regexp.MustCompile(`(?m)^\s*(Not)?Action\s*=\s*(.*)$`)
	resourceLine = regexp.MustCompile(`(?m)^\s*(Not)?Resource\s*=\s*(.*)$`)
)

// policyProblems lists what makes a jsonencode'd policy too broad: a wildcard or missing action,
// a bare wildcard or missing resource, or NotAction/NotResource.
func policyProblems(policy string) []string {
	var problems []string
	if strings.Contains(policy, "NotAction") || strings.Contains(policy, "NotResource") {
		problems = append(problems, "uses NotAction or NotResource")
	}
	actions := actionLine.FindAllStringSubmatch(policy, -1)
	if len(actions) == 0 {
		problems = append(problems, "names no action")
	}
	for _, m := range actions {
		for _, a := range regexp.MustCompile(`"([^"]*)"`).FindAllStringSubmatch(m[2], -1) {
			if a[1] == "" || strings.Contains(a[1], "*") {
				problems = append(problems, fmt.Sprintf("allows the action %q", a[1]))
			}
		}
	}
	resources := resourceLine.FindAllStringSubmatch(policy, -1)
	if len(resources) == 0 {
		problems = append(problems, "names no resource")
	}
	for _, m := range resources {
		if regexp.MustCompile(`"\*"`).MatchString(m[2]) {
			problems = append(problems, "allows an action on every resource")
		}
	}
	return problems
}

func TestPolicyProblemsCatchesWildcards(t *testing.T) {
	for _, s := range []string{
		"{\n Action = \"s3:*\"\n Resource = \"arn:aws:s3:::b/*\"\n}",
		"{\n Action = [\"s3:GetObject\", \"*\"]\n Resource = \"arn:aws:s3:::b/*\"\n}",
		"{\n Action = \"s3:GetObject\"\n Resource = \"*\"\n}",
		"{\n Action = \"s3:GetObject\"\n Resource = [\"arn:aws:s3:::b/*\", \"*\"]\n}",
		"{\n NotAction = \"iam:*\"\n Resource = \"arn:aws:s3:::b/*\"\n}",
		"{\n Action = \"s3:GetObject\"\n}",
	} {
		if len(policyProblems(s)) == 0 {
			t.Errorf("policyProblems passed %q", s)
		}
	}
	ok := "{\n Action = [\"s3:GetObject\"]\n Resource = \"arn:aws:s3:::b/releases/*\"\n}"
	if problems := policyProblems(ok); len(problems) > 0 {
		t.Errorf("policyProblems(%q) = %v, want none", ok, problems)
	}
}

// Things that must never be in the repository: an AWS account id (12 digits), an access key id,
// an email address.
var leaks = map[string]*regexp.Regexp{
	"account id":    regexp.MustCompile(`(^|[^0-9])[0-9]{12}([^0-9]|$)`),
	"access key id": regexp.MustCompile(`(AKIA|ASIA)[0-9A-Z]{16}`),
	"email address": regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}`),
}

func TestNoAccountIdKeysOrEmail(t *testing.T) {
	files, err := filepath.Glob("*")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, workflowPath)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue // this file holds the patterns and their examples
		}
		if st, err := os.Stat(f); err != nil || st.IsDir() {
			continue
		}
		if f == ".terraform.lock.hcl" {
			continue // provider checksums are hex strings that can look like anything
		}
		text := string(readFile(t, f))
		for what, re := range leaks {
			if m := re.FindString(text); m != "" {
				t.Errorf("%s contains what looks like an %s: %q", f, what, m)
			}
		}
	}
}

func TestLeakPatterns(t *testing.T) {
	for what, cases := range map[string]struct{ caught, missed []string }{
		"account id": {
			caught: []string{"arn:aws:iam::123456789012:role/x", "123456789012"},
			missed: []string{"Count: 7", "1234567890123", "ami-0123456789abcdef0"},
		},
		"access key id": {
			caught: []string{"AKIAIOSFODNN7EXAMPLE"},
			missed: []string{"secrets.AWS_ACCESS_KEY"},
		},
		"email address": {
			caught: []string{"owner@example.com", "a.b+c@mail.example.org"},
			missed: []string{"actions/checkout@v7", "configure-aws-credentials@v6", `^[^@\\s]+@[^@\\s]+\\.[^@\\s]+$`},
		},
	} {
		for _, s := range cases.caught {
			if !leaks[what].MatchString(s) {
				t.Errorf("the %s pattern misses %q", what, s)
			}
		}
		for _, s := range cases.missed {
			if leaks[what].MatchString(s) {
				t.Errorf("the %s pattern catches %q", what, s)
			}
		}
	}
}

// TestDeployScriptMatchesConfig checks that deploy.sh reads only outputs the configuration
// declares and sets only variables it declares.
func TestDeployScriptMatchesConfig(t *testing.T) {
	c := loadConfig(t)
	script := string(readFile(t, "deploy.sh"))
	used := func(re string) []string {
		var names []string
		for _, m := range regexp.MustCompile(re).FindAllStringSubmatch(script, -1) {
			names = append(names, m[1])
		}
		if len(names) == 0 {
			t.Fatalf("deploy.sh has no match for %s", re)
		}
		return names
	}
	for _, name := range used(`\$\(output(?:_json)? ([a-z_]+)\)`) {
		if _, ok := c.outputs[name]; !ok {
			t.Errorf("deploy.sh reads the output %s, which the configuration lacks", name)
		}
	}
	for _, name := range used(`TF_VAR_([a-z_]+)=`) {
		if _, ok := c.variables[name]; !ok {
			t.Errorf("deploy.sh sets the variable %s, which the configuration lacks", name)
		}
	}
	if strings.Contains(script, "cloudformation") {
		t.Error("deploy.sh still calls CloudFormation")
	}
}

// jobs splits the workflow's jobs section into one text per job.
func jobs(t *testing.T, wf string) map[string]string {
	t.Helper()
	_, section, ok := strings.Cut(wf, "\njobs:\n")
	if !ok {
		t.Fatal("cloud-deploy.yml has no jobs")
	}
	out := map[string]string{}
	var name string
	for _, line := range strings.SplitAfter(section, "\n") {
		if m := regexp.MustCompile(`^  ([a-z-]+):\n$`).FindStringSubmatch(line); m != nil {
			name = m[1]
			continue
		}
		if name != "" {
			out[name] += line
		}
	}
	return out
}

func TestWorkflow(t *testing.T) {
	wf := string(readFile(t, workflowPath))
	for _, want := range []string{
		"  workflow_dispatch:\n",
		"permissions:\n  contents: read\n\n",
		"  AWS_REGION: us-east-2\n",
		"run: go test -tags integration ./internal/cloud/... ./cmd/guild-cloud/... ./deploy/...\n",
		"aws-access-key-id: ${{ secrets.AWS_ACCESS_KEY }}\n",
		"aws-secret-access-key: ${{ secrets.AWS_ACCESS_KEY_SECRET }}\n",
		"role-to-assume: ${{ vars.AWS_ROLE_ARN }}\n",
		"GUILD_CLOUD_ALERT_EMAIL: ${{ vars.GUILD_CLOUD_ALERT_EMAIL }}\n",
		`run: deploy/cloud/aws/deploy.sh "$SHA" dist/guild-cloud`,
		"tofu fmt -check -recursive deploy/cloud/aws\n",
		"tofu -chdir=deploy/cloud/aws init -backend=false -input=false",
		"tofu -chdir=deploy/cloud/aws validate",
	} {
		if !strings.Contains(wf, want) {
			t.Errorf("cloud-deploy.yml lacks %q", want)
		}
	}
	if strings.Contains(wf, "cloudformation") || strings.Contains(wf, "template.json") {
		t.Error("cloud-deploy.yml still mentions CloudFormation")
	}

	// Pull requests and pushes to master watch the same files.
	paths := "    paths:\n      - internal/cloud/**\n      - internal/id/**\n      - cmd/guild-cloud/**\n      - deploy/cloud/**\n      - go.mod\n      - go.sum\n      - .github/workflows/cloud-deploy.yml\n"
	for _, trigger := range []string{"  pull_request:\n", "  push:\n    branches: [master]\n"} {
		if !strings.Contains(wf, trigger+strings.TrimPrefix(paths, "")) {
			t.Errorf("cloud-deploy.yml lacks %q followed by the service paths", trigger)
		}
	}
	// A plan has its own concurrency group; a deploy is never cancelled.
	for _, want := range []string{"format('guild-cloud-plan-{0}', github.event.pull_request.number) || 'guild-cloud-deploy'", "cancel-in-progress: ${{ github.event_name == 'pull_request' }}"} {
		if !strings.Contains(wf, want) {
			t.Errorf("cloud-deploy.yml lacks %q", want)
		}
	}

	byName := jobs(t, wf)
	for _, name := range []string{"build", "plan-with-keys", "plan-with-role", "deploy-with-keys", "deploy-with-role"} {
		if byName[name] == "" {
			t.Fatalf("no job %s in %v", name, slices.Sorted(maps.Keys(byName)))
		}
	}
	if len(byName) != 5 {
		t.Errorf("jobs = %v, want build, two plan jobs and two deploy jobs", slices.Sorted(maps.Keys(byName)))
	}
	for name, job := range byName {
		plan, deploy := strings.HasPrefix(name, "plan-"), strings.HasPrefix(name, "deploy-")
		role := strings.HasSuffix(name, "-role")
		// Only the role jobs may ask for an OIDC token.
		if has := strings.Contains(job, "id-token: write"); has != role {
			t.Errorf("%s: id-token: write = %v, want %v", name, has, role)
		}
		if plan || deploy {
			if !strings.Contains(job, "    needs: build\n") {
				t.Errorf("%s does not need the build job (the tests)", name)
			}
			if !strings.Contains(job, "          GUILD_CLOUD_DOMAIN: ${{ vars.GUILD_CLOUD_DOMAIN }}\n") {
				t.Errorf("%s does not pass GUILD_CLOUD_DOMAIN, so its plan or deploy would drop the domain", name)
			}
			for _, want := range []string{
				"          GUILD_CLOUD_CLOUDFLARE_ZONE_ID: ${{ vars.GUILD_CLOUD_CLOUDFLARE_ZONE_ID }}\n",
				"          CLOUDFLARE_API_TOKEN: ${{ secrets.CLOUDFLARE_API_TOKEN }}\n",
			} {
				if !strings.Contains(job, want) {
					t.Errorf("%s lacks %q, so it cannot keep the domain's records in Cloudflare", name, want)
				}
			}
		} else if strings.Contains(job, "CLOUDFLARE_API_TOKEN") {
			t.Errorf("%s gets the Cloudflare token; only the plan and deploy jobs need it", name)
		}
		if role != strings.Contains(job, "role-to-assume:") {
			t.Errorf("%s: role-to-assume does not match its name", name)
		}
		if got, want := strings.Contains(job, "if: vars.AWS_ROLE_ARN") || strings.Contains(job, "vars.AWS_ROLE_ARN "), plan || deploy; got != want {
			t.Errorf("%s: chooses by AWS_ROLE_ARN = %v, want %v", name, got, want)
		}
		switch {
		case deploy:
			// Never on a pull request: a deploy applies.
			if !strings.Contains(job, "    if: github.event_name != 'pull_request' && ") {
				t.Errorf("%s can run on a pull request, which would apply it", name)
			}
			if strings.Contains(job, "plan.sh") || strings.Contains(job, "pull-requests: write") {
				t.Errorf("%s plans or comments; that is the plan jobs' work", name)
			}
		case plan:
			if !strings.Contains(job, "    if: github.event_name == 'pull_request' && github.event.pull_request.head.repo.full_name == github.repository && ") {
				t.Errorf("%s must run only on pull requests from this repository (forks get no secrets)", name)
			}
			if strings.Contains(job, "deploy.sh") || strings.Contains(job, "tofu apply") {
				t.Errorf("%s applies", name)
			}
			for _, want := range []string{
				"      pull-requests: write\n",
				`run: deploy/cloud/aws/plan.sh "$SHA" "$RUN_URL"`,
				`run: deploy/cloud/aws/post-plan-comment.sh "$PR" "$PLAN_OUT/plan-comment.md"`,
				"        if: always()\n", // the comment also says when the plan failed
				"SHA: ${{ github.event.pull_request.head.sha }}\n",
			} {
				if !strings.Contains(job, want) {
					t.Errorf("%s lacks %q", name, want)
				}
			}
		}
		// Every job that runs tofu installs it, without the wrapper that changes its output.
		if !strings.Contains(job, "uses: opentofu/setup-opentofu@") || !strings.Contains(job, "tofu_wrapper: false") {
			t.Errorf("%s does not install OpenTofu without the wrapper", name)
		}
	}
}

// bashFunc runs a shell snippet after sourcing script (plan.sh or deploy.sh), which then defines
// only its functions.
func bashFunc(t *testing.T, script string, env []string, snippet string) string {
	t.Helper()
	cmd := exec.Command("bash", "-c", "source ./"+script+" && "+snippet)
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}, env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", snippet, err, out)
	}
	return string(out)
}

func TestPlanHidesAccountIdAndEmail(t *testing.T) {
	plan := "arn:aws:iam::123456789012:role/x\nbucket guild-cloud-tfstate-123456789012-us-east-2\nowner@example.test gets mail\nsize = 8\n"
	got := bashFunc(t, "plan.sh", []string{"TF_VAR_alert_email=owner@example.test"}, "mask_secrets <<'EOF'\n"+plan+"EOF")
	for _, leak := range []string{"123456789012", "owner@example.test"} {
		if strings.Contains(got, leak) {
			t.Errorf("masked plan still holds %q:\n%s", leak, got)
		}
	}
	for _, keep := range []string{"arn:aws:iam::<account>:role/x", "tfstate-<account>-us-east-2", "<email> gets mail", "size = 8"} {
		if !strings.Contains(got, keep) {
			t.Errorf("masked plan lacks %q:\n%s", keep, got)
		}
	}
	// Two ids side by side are both caught.
	if got := bashFunc(t, "plan.sh", nil, "mask_secrets <<'EOF'\n111111111111 222222222222\nEOF"); strings.Contains(got, "1111") || strings.Contains(got, "2222") {
		t.Errorf("adjacent ids not masked: %q", got)
	}
}

func TestPlanCommentIsCutToTheLimit(t *testing.T) {
	long := strings.Repeat("a line of the plan\n", 200)
	got := bashFunc(t, "plan.sh", []string{"PLAN_LIMIT=500"}, "cut_to_limit <<'EOF'\n"+long+"EOF")
	if len(got) > 500+200 || !strings.Contains(got, "cut here") {
		t.Errorf("a long plan came back %d bytes without the note:\n%s", len(got), got)
	}
	if strings.Contains(got, "a line of the pl\n") {
		t.Error("the cut landed inside a line")
	}
	short := bashFunc(t, "plan.sh", []string{"PLAN_LIMIT=500"}, "cut_to_limit <<'EOF'\nPlan: 1 to add.\nEOF")
	if strings.TrimSpace(short) != "Plan: 1 to add." {
		t.Errorf("a short plan changed: %q", short)
	}
}

func TestPlanScriptsUseOnlyDeclaredVariablesAndNeverApply(t *testing.T) {
	c := loadConfig(t)
	for _, f := range []string{"plan.sh", "tofu-init.sh", "post-plan-comment.sh"} {
		script := string(readFile(t, f))
		for _, m := range regexp.MustCompile(`TF_VAR_([a-z_]+)=`).FindAllStringSubmatch(script, -1) {
			if _, ok := c.variables[m[1]]; !ok {
				t.Errorf("%s sets the variable %s, which the configuration lacks", f, m[1])
			}
		}
		if strings.Contains(script, "tofu apply") || strings.Contains(script, "-auto-approve") || strings.Contains(script, "destroy") {
			t.Errorf("%s changes infrastructure", f)
		}
	}
	plan := string(readFile(t, "plan.sh"))
	if !strings.Contains(plan, "-lock=false") || !strings.Contains(plan, "tofu-init.sh\" no-create") {
		t.Error("plan.sh must plan without the lock and without creating the state bucket")
	}
	if !strings.Contains(string(readFile(t, "deploy.sh")), `tofu-init.sh" create`) {
		t.Error("deploy.sh must create the state bucket through tofu-init.sh")
	}
	comment := string(readFile(t, "post-plan-comment.sh"))
	if !strings.Contains(comment, "<!-- guild-cloud-plan -->") || !strings.Contains(plan, "<!-- guild-cloud-plan -->") {
		t.Error("the plan comment and its poster must share one marker")
	}
}

// deploy.sh tells the owner to set the address Guild ships when it differs from the deploy's. It
// finds it with a pattern; this keeps the pattern and the declaration in step.
func TestDeployScriptFindsTheShippedAddress(t *testing.T) {
	script := string(readFile(t, "deploy.sh"))
	if !strings.Contains(script, `s/^const DefaultCloudURL = "([^"]*)"$/\1/p' "$here/../../../internal/config/config.go"`) {
		t.Fatal("deploy.sh does not read DefaultCloudURL from internal/config/config.go")
	}
	config := string(readFile(t, "../../../internal/config/config.go"))
	if !regexp.MustCompile(`(?m)^const DefaultCloudURL = "[^"]*"$`).MatchString(config) {
		t.Error("DefaultCloudURL is not declared as `const DefaultCloudURL = \"...\"` on one line, which deploy.sh reads")
	}
	if !strings.Contains(script, "CloudDefaults.address") {
		t.Error("deploy.sh does not tell the owner to set AgentKit's CloudDefaults.address too")
	}
	if !strings.Contains(script, "GuildCloudURL") {
		t.Error("deploy.sh does not tell the owner to set the iPhone app's address too")
	}
}

// A repository may use SHA-1 (40 hex) or SHA-256 (64 hex) object ids, and the deploy gets the full
// commit id either way. Both scripts must accept both and refuse anything else, before they touch
// AWS. This repository is SHA-256, which once made every deploy fail on "not a full commit sha".
func TestScriptsAcceptFullCommitShas(t *testing.T) {
	sha1 := strings.Repeat("a1", 20)
	sha256 := strings.Repeat("0f", 32)
	cases := []struct {
		sha  string
		good bool
	}{
		{sha1, true},
		{sha256, true},
		{"abc123", false},
		{sha256[:63], false},
		{sha1 + "0", false},
		{strings.ToUpper(sha1), false},
	}
	run := func(script string, args ...string) string {
		t.Helper()
		cmd := exec.Command("bash", append([]string{script}, args...)...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "AWS_REGION=us-east-2"}
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	missing := filepath.Join(t.TempDir(), "no-such-binary")
	for _, c := range cases {
		deploy := run("./deploy.sh", c.sha, missing)
		host := run("./host-setup.sh", t.TempDir(), c.sha, "not-a-volume", "us-east-2")
		wantDeploy, wantHost := "no binary at", "not a volume id"
		if !c.good {
			wantDeploy, wantHost = "not a full commit sha", "not a full commit sha"
		}
		if !strings.Contains(deploy, wantDeploy) {
			t.Errorf("deploy.sh with %q: want %q, got:\n%s", c.sha, wantDeploy, deploy)
		}
		if !strings.Contains(host, wantHost) {
			t.Errorf("host-setup.sh with %q: want %q, got:\n%s", c.sha, wantHost, host)
		}
	}
}

// The deploy's health check must pass before any DNS exists, so it asks CloudFront's own name.
func TestDeployHealthCheckUsesCloudFront(t *testing.T) {
	script := string(readFile(t, "deploy.sh"))
	for _, want := range []string{"url=$(output cloudfront_url)\n", `wait_until "$url/healthz to answer" 900 answers "$url"`} {
		if !strings.Contains(script, want) {
			t.Errorf("deploy.sh lacks %q", want)
		}
	}
}

func TestDeployDomainSummary(t *testing.T) {
	const domain = "api.example.test"
	// summary runs domain_summary with curl replaced by a stub that logs its arguments and prints
	// healthz's answer.
	summary := func(t *testing.T, domain, healthz string) (out, calls string) {
		t.Helper()
		log := filepath.Join(t.TempDir(), "curl")
		stub := `curl() { echo "$*" >>"$CURL_LOG"; [ -n "$HEALTHZ" ] && echo "$HEALTHZ"; }; `
		out = bashFunc(t, "deploy.sh", []string{"CURL_LOG=" + log, "HEALTHZ=" + healthz, "DOMAIN=" + domain},
			stub+`domain_summary "$DOMAIN"; echo "exit=$?"`)
		b, err := os.ReadFile(log)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return out, string(b)
	}
	// The records are OpenTofu's now: nothing is left for the owner to add or re-run.
	noManualSteps := func(t *testing.T, out string) {
		t.Helper()
		for _, never := range []string{"| Name | Type | Value |", "CNAME", "Run workflow", "run this workflow again"} {
			if strings.Contains(out, never) {
				t.Errorf("summary still asks for manual DNS work (%q):\n%s", never, out)
			}
		}
	}
	oneCheck := "-fsS --max-time 10 https://" + domain + "/healthz\n"

	t.Run("answering", func(t *testing.T) {
		out, calls := summary(t, domain, "ok")
		for _, want := range []string{"### Custom domain", "`https://" + domain + "` answers.", "exit=0"} {
			if !strings.Contains(out, want) {
				t.Errorf("summary lacks %q:\n%s", want, out)
			}
		}
		if strings.Contains(out, "does not answer") {
			t.Errorf("summary says the answering domain does not answer:\n%s", out)
		}
		noManualSteps(t, out)
		if calls != oneCheck {
			t.Errorf("curl calls = %q, want one: %q", calls, oneCheck)
		}
	})
	t.Run("not answering", func(t *testing.T) {
		out, calls := summary(t, domain, "")
		for _, want := range []string{"### Custom domain", "`https://" + domain + "` does not answer yet", "few minutes", "managed by OpenTofu in Cloudflare", "exit=0"} {
			if !strings.Contains(out, want) {
				t.Errorf("summary lacks %q:\n%s", want, out)
			}
		}
		noManualSteps(t, out)
		if calls != oneCheck {
			t.Errorf("curl calls = %q, want one: %q", calls, oneCheck)
		}
	})
	t.Run("no domain", func(t *testing.T) {
		out, calls := summary(t, "", "ok")
		if strings.TrimSpace(out) != "exit=0" || calls != "" {
			t.Errorf("summary with no domain = %q (curl %q), want nothing", out, calls)
		}
	})
}

// runStubbed runs script with args and env, with aws and tofu replaced by stubs that log their
// calls (aws also the zone id tofu would get, once it is exported) and fail. curl is a stub too, so nothing reaches the
// network: it logs its arguments and what it reads, then prints CURL_ANSWER, failing without one.
// It returns the output, whether the script failed, and the aws and tofu calls.
func runStubbed(t *testing.T, script string, env []string, args ...string) (out string, failed bool, calls string) {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(t.TempDir(), "calls")
	stubs := map[string]string{
		"aws":  "#!/bin/sh\necho \"aws $* zone=$TF_VAR_cloudflare_zone_id\" >>\"$STUB_LOG\"\nexit 1\n",
		"tofu": "#!/bin/sh\necho \"tofu $*\" >>\"$STUB_LOG\"\nexit 1\n",
		"curl": "#!/bin/sh\n{ echo \"curl $*\"; cat; } >>\"${CURL_LOG:-/dev/null}\"\n[ -n \"$CURL_ANSWER\" ] || exit 22\necho \"$CURL_ANSWER\"\n",
	}
	for name, stub := range stubs {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(stub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("bash", append([]string{script}, args...)...)
	cmd.Env = append([]string{"PATH=" + bin + ":" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "TMPDIR=" + t.TempDir(), "AWS_REGION=us-east-2", "STUB_LOG=" + log}, env...)
	b, err := cmd.CombinedOutput()
	if err != nil {
		if _, ok := err.(*exec.ExitError); !ok {
			t.Fatal(err)
		}
	}
	logged, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b), !cmd.ProcessState.Success(), string(logged)
}

const testZoneID = "0123456789abcdef0123456789abcdef"

// tokenCases are the Cloudflare settings the scripts check before they touch AWS: only a domain
// without a token stops them.
var tokenCases = []struct {
	name    string
	env     []string
	stopped bool
}{
	{"domain without token", []string{"GUILD_CLOUD_DOMAIN=api.example.test"}, true},
	{"domain with token", []string{"GUILD_CLOUD_DOMAIN=api.example.test", "CLOUDFLARE_API_TOKEN=not-a-real-token", "GUILD_CLOUD_CLOUDFLARE_ZONE_ID=" + testZoneID}, false},
	{"no domain, no token", nil, false},
}

func TestDeployNeedsCloudflareTokenWithDomain(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "guild-cloud")
	if err := os.WriteFile(binary, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	const message = "Set the repository secret CLOUDFLARE_API_TOKEN"
	for _, tc := range tokenCases {
		t.Run(tc.name, func(t *testing.T) {
			env := append([]string{"GUILD_CLOUD_ALERT_EMAIL=owner@example.test"}, tc.env...)
			out, failed, calls := runStubbed(t, "./deploy.sh", env, strings.Repeat("a1", 20), binary)
			if !failed {
				t.Fatalf("deploy.sh succeeded against failing aws and tofu stubs:\n%s", out)
			}
			if got := strings.Contains(out, message); got != tc.stopped {
				t.Errorf("asks for the token = %v, want %v:\n%s", got, tc.stopped, out)
			}
			if touched := calls != ""; touched == tc.stopped {
				t.Errorf("calls to aws or tofu = %q; want them only when the check passes", calls)
			}
		})
	}
}

func TestPlanNeedsCloudflareTokenWithDomain(t *testing.T) {
	const message = "**The plan could not run.** Set the repository secret `CLOUDFLARE_API_TOKEN`."
	for _, tc := range tokenCases {
		t.Run(tc.name, func(t *testing.T) {
			planOut := t.TempDir()
			env := append([]string{"GUILD_CLOUD_ALERT_EMAIL=owner@example.test", "PLAN_OUT=" + planOut}, tc.env...)
			out, failed, calls := runStubbed(t, "./plan.sh", env, strings.Repeat("a1", 20), "https://example.test/run")
			if !failed {
				t.Fatalf("plan.sh succeeded against failing aws and tofu stubs:\n%s", out)
			}
			commentPath := filepath.Join(planOut, "plan-comment.md")
			if _, err := os.Stat(commentPath); err != nil {
				t.Fatalf("plan.sh wrote no plan-comment.md (%v):\n%s", err, out)
			}
			comment := string(readFile(t, commentPath))
			if got := strings.Contains(comment, message); got != tc.stopped {
				t.Errorf("comment asks for the token = %v, want %v:\n%s", got, tc.stopped, comment)
			}
			if tc.stopped && !strings.Contains(out, "::error::Set the repository secret CLOUDFLARE_API_TOKEN.") {
				t.Errorf("plan.sh does not report the missing token in the log:\n%s", out)
			}
			if touched := calls != ""; touched == tc.stopped {
				t.Errorf("calls to aws or tofu = %q; want them only when the check passes", calls)
			}
		})
	}
}

// zoneAnswer is what Cloudflare's zone list answers for a name with one zone.
const zoneAnswer = `{"success":true,"result":[{"id":"` + testZoneID + `","name":"example.test"}]}`

// TestCloudflareZoneLookup checks that cloudflare-zone.sh finds the zone of a domain by asking for
// it and then its parent names, sends the token only on curl's standard input, and fails plainly
// when no zone is found or Cloudflare refuses.
func TestCloudflareZoneLookup(t *testing.T) {
	const token = "not-a-real-token"
	// lookup runs cloudflare-zone.sh with a curl stub that answers zoneAnswer only for the name zone.
	lookup := func(t *testing.T, domain, zone string, refuse bool) (out string, failed bool, calls string) {
		t.Helper()
		bin := t.TempDir()
		log := filepath.Join(t.TempDir(), "curl")
		stub := "#!/bin/sh\n{ echo \"curl $*\"; cat; } >>\"$CURL_LOG\"\n" +
			"[ -z \"$REFUSE\" ] || exit 22\n" +
			"case \"$*\" in *\"zones?name=$ZONE&\"*) echo '" + zoneAnswer + "' ;; *) echo '{\"success\":true,\"result\":[]}' ;; esac\n"
		if err := os.WriteFile(filepath.Join(bin, "curl"), []byte(stub), 0o755); err != nil {
			t.Fatal(err)
		}
		refuseEnv := ""
		if refuse {
			refuseEnv = "1"
		}
		cmd := exec.Command("bash", "./cloudflare-zone.sh", domain)
		cmd.Env = []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "CURL_LOG=" + log,
			"CLOUDFLARE_API_TOKEN=" + token, "ZONE=" + zone, "REFUSE=" + refuseEnv}
		b, err := cmd.CombinedOutput()
		if _, ok := err.(*exec.ExitError); err != nil && !ok {
			t.Fatal(err)
		}
		logged, err := os.ReadFile(log)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return string(b), !cmd.ProcessState.Success(), string(logged)
	}

	t.Run("subdomain", func(t *testing.T) {
		out, failed, calls := lookup(t, "api.example.test", "example.test", false)
		if failed || strings.TrimSpace(out) != testZoneID {
			t.Fatalf("lookup = %q (failed %v), want %s", out, failed, testZoneID)
		}
		for _, want := range []string{"zones?name=api.example.test&", "zones?name=example.test&", "Authorization: Bearer " + token} {
			if !strings.Contains(calls, want) {
				t.Errorf("curl calls lack %q:\n%s", want, calls)
			}
		}
		for _, line := range strings.Split(calls, "\n") {
			if strings.HasPrefix(line, "curl ") && strings.Contains(line, token) {
				t.Errorf("the token is on curl's command line: %s", line)
			}
		}
	})
	t.Run("apex", func(t *testing.T) {
		out, failed, calls := lookup(t, "example.test", "example.test", false)
		if failed || strings.TrimSpace(out) != testZoneID {
			t.Fatalf("lookup = %q (failed %v), want %s", out, failed, testZoneID)
		}
		if n := strings.Count(calls, "curl "); n != 1 {
			t.Errorf("curl was called %d times, want once:\n%s", n, calls)
		}
	})
	t.Run("no zone", func(t *testing.T) {
		out, failed, _ := lookup(t, "api.example.test", "other.test", false)
		if !failed || !strings.Contains(out, "GUILD_CLOUD_CLOUDFLARE_ZONE_ID") || strings.Contains(out, testZoneID) {
			t.Errorf("lookup without a zone = %q (failed %v), want a failure naming the variable", out, failed)
		}
	})
	t.Run("refused", func(t *testing.T) {
		out, failed, calls := lookup(t, "api.example.test", "example.test", true)
		if !failed || !strings.Contains(out, "CLOUDFLARE_API_TOKEN") {
			t.Errorf("refused lookup = %q (failed %v), want a failure naming the token", out, failed)
		}
		if n := strings.Count(calls, "curl "); n != 1 {
			t.Errorf("curl was called %d times after a refusal, want once:\n%s", n, calls)
		}
	})
}

// zoneCases are a domain and token without GUILD_CLOUD_CLOUDFLARE_ZONE_ID: the scripts look the
// zone up and give it to tofu, or stop before AWS when Cloudflare has none.
var zoneCases = []struct {
	name   string
	answer string
	found  bool
}{
	{"zone found", zoneAnswer, true},
	{"zone not found", `{"success":true,"result":[]}`, false},
}

func TestDeployFindsCloudflareZoneWithoutVariable(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "guild-cloud")
	if err := os.WriteFile(binary, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range zoneCases {
		t.Run(tc.name, func(t *testing.T) {
			env := []string{"GUILD_CLOUD_ALERT_EMAIL=owner@example.test", "GUILD_CLOUD_DOMAIN=api.example.test",
				"CLOUDFLARE_API_TOKEN=not-a-real-token", "CURL_ANSWER=" + tc.answer}
			out, failed, calls := runStubbed(t, "./deploy.sh", env, strings.Repeat("a1", 20), binary)
			if !failed {
				t.Fatalf("deploy.sh succeeded against failing aws and tofu stubs:\n%s", out)
			}
			if tc.found {
				// tofu-init.sh fails against the aws stub before tofu runs, so the output says
				// which zone the apply gets.
				if !strings.Contains(out, "Found the Cloudflare zone of api.example.test: "+testZoneID+".") || calls == "" {
					t.Errorf("deploy.sh did not find the zone and go on; calls %q, output:\n%s", calls, out)
				}
				return
			}
			if calls != "" || !strings.Contains(out, "::error::Could not find the Cloudflare zone of api.example.test") {
				t.Errorf("deploy.sh without a zone: calls %q, output:\n%s\nwant it to stop before aws and tofu", calls, out)
			}
		})
	}
}

func TestPlanFindsCloudflareZoneWithoutVariable(t *testing.T) {
	for _, tc := range zoneCases {
		t.Run(tc.name, func(t *testing.T) {
			planOut := t.TempDir()
			env := []string{"GUILD_CLOUD_ALERT_EMAIL=owner@example.test", "PLAN_OUT=" + planOut, "GUILD_CLOUD_DOMAIN=api.example.test",
				"CLOUDFLARE_API_TOKEN=not-a-real-token", "CURL_ANSWER=" + tc.answer}
			out, failed, calls := runStubbed(t, "./plan.sh", env, strings.Repeat("a1", 20), "https://example.test/run")
			if !failed {
				t.Fatalf("plan.sh succeeded against failing aws and tofu stubs:\n%s", out)
			}
			comment := string(readFile(t, filepath.Join(planOut, "plan-comment.md")))
			if tc.found {
				// tofu-init.sh fails against the aws stub, before tofu plan.
				if strings.Contains(comment, "zone of the domain was not found") || !strings.Contains(calls, "zone="+testZoneID) {
					t.Errorf("plan.sh stopped at the zone lookup; calls %q, comment:\n%s", calls, comment)
				}
				return
			}
			if calls != "" || !strings.Contains(comment, "**The plan could not run.** The Cloudflare zone of the domain was not found.") {
				t.Errorf("plan.sh without a zone: calls %q, comment:\n%s", calls, comment)
			}
		})
	}
}

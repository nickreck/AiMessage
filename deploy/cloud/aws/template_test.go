// Package aws holds the Guild cloud's AWS deployment: template.json (CloudFormation), the scripts
// that set up the hosts and deploy a release, and the systemd unit. These tests check the
// properties the deployment promises, since nothing here can be run without an AWS account.
package aws

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The workflow that deploys this folder, relative to it.
const workflowPath = "../../../.github/workflows/cloud-deploy.yml"

// AWS managed CloudFront policies; their ids are the same in every account.
const (
	cachingDisabled           = "4135ea2d-6df8-44a3-9df3-4b5a84be39ad"
	allViewerExceptHostHeader = "b689b0a8-53d0-40ab-baf2-68738e2966ac"
)

type template struct {
	Parameters map[string]map[string]any
	Resources  map[string]resource
	Outputs    map[string]map[string]any
}

type resource struct {
	Type           string
	Condition      string
	DependsOn      any
	DeletionPolicy string
	Properties     map[string]any
}

func loadTemplate(t *testing.T) template {
	t.Helper()
	var tpl template
	if err := json.Unmarshal(readFile(t, "template.json"), &tpl); err != nil {
		t.Fatalf("template.json: %v", err)
	}
	return tpl
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func ref(name string) map[string]any { return map[string]any{"Ref": name} }

// resource returns the named resource, failing unless it has the given type.
func (tpl template) resource(t *testing.T, name, typ string) resource {
	t.Helper()
	r, ok := tpl.Resources[name]
	if !ok {
		t.Fatalf("no resource %s", name)
	}
	if r.Type != typ {
		t.Fatalf("%s is a %s, want %s", name, r.Type, typ)
	}
	return r
}

// ofType returns the names of the resources of one type, sorted.
func (tpl template) ofType(typ string) []string {
	var names []string
	for name, r := range tpl.Resources {
		if r.Type == typ {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// only returns the one resource of a type, failing if there are none or several.
func (tpl template) only(t *testing.T, typ string) (string, resource) {
	t.Helper()
	names := tpl.ofType(typ)
	if len(names) != 1 {
		t.Fatalf("want exactly one %s, have %v", typ, names)
	}
	return names[0], tpl.Resources[names[0]]
}

// refName returns the resource a {"Ref": name} points at, failing for anything else.
func refName(t *testing.T, v any) string {
	t.Helper()
	m, _ := v.(map[string]any)
	name, _ := m["Ref"].(string)
	if len(m) != 1 || name == "" {
		t.Fatalf("want a Ref, have %v", v)
	}
	return name
}

// primaryInterface returns an instance's first network interface.
func primaryInterface(t *testing.T, r resource) map[string]any {
	t.Helper()
	nics, _ := r.Properties["NetworkInterfaces"].([]any)
	if len(nics) != 1 {
		t.Fatalf("want one network interface, have %v", r.Properties["NetworkInterfaces"])
	}
	return nics[0].(map[string]any)
}

// ingressRules returns every ingress rule in the template: inline ones and
// AWS::EC2::SecurityGroupIngress resources, keyed by where they are.
func (tpl template) ingressRules() map[string]map[string]any {
	rules := map[string]map[string]any{}
	for name, r := range tpl.Resources {
		switch r.Type {
		case "AWS::EC2::SecurityGroup":
			inline, _ := r.Properties["SecurityGroupIngress"].([]any)
			for i, rule := range inline {
				rules[fmt.Sprintf("%s[%d]", name, i)] = rule.(map[string]any)
			}
		case "AWS::EC2::SecurityGroupIngress":
			rules[name] = r.Properties
		}
	}
	return rules
}

func TestServiceAcceptsOnlyCloudFrontOnPort8080(t *testing.T) {
	tpl := loadTemplate(t)
	instance := tpl.resource(t, "ServiceInstance", "AWS::EC2::Instance")
	groups, _ := primaryInterface(t, instance)["GroupSet"].([]any)
	if len(groups) != 1 {
		t.Fatalf("service instance security groups = %v, want one", groups)
	}
	group := refName(t, groups[0])
	if _, inline := tpl.resource(t, group, "AWS::EC2::SecurityGroup").Properties["SecurityGroupIngress"]; inline {
		t.Fatalf("%s has inline ingress rules; the only rule must be the CloudFront one", group)
	}

	var rules []string
	for _, name := range tpl.ofType("AWS::EC2::SecurityGroupIngress") {
		if reflect.DeepEqual(tpl.Resources[name].Properties["GroupId"], ref(group)) {
			rules = append(rules, name)
		}
	}
	if len(rules) != 1 {
		t.Fatalf("ingress rules on %s = %v, want exactly one", group, rules)
	}
	rule := tpl.Resources[rules[0]]
	want := map[string]any{
		"Description":           rule.Properties["Description"],
		"GroupId":               ref(group),
		"IpProtocol":            "tcp",
		"FromPort":              8080.0,
		"ToPort":                8080.0,
		"SourceSecurityGroupId": ref("CloudFrontOriginSecurityGroupId"),
	}
	if !reflect.DeepEqual(rule.Properties, want) {
		t.Errorf("%s = %v, want only port 8080 from CloudFront's VPC origin group: %v", rules[0], rule.Properties, want)
	}
	// Until the origin group is known the service accepts nothing; the rule must go before the
	// origin when the stack is deleted, or CloudFront could not delete its group.
	if rule.Condition != "HasOriginSecurityGroup" || rule.DependsOn != "VpcOrigin" {
		t.Errorf("%s: Condition %q DependsOn %v, want HasOriginSecurityGroup and VpcOrigin", rules[0], rule.Condition, rule.DependsOn)
	}
	param := tpl.Parameters["CloudFrontOriginSecurityGroupId"]
	if param["Default"] != "" || param["AllowedPattern"] != "^(sg-[0-9a-f]+)?$" {
		t.Errorf("CloudFrontOriginSecurityGroupId = %v, want an empty default and only security group ids", param)
	}

	origin := tpl.resource(t, "VpcOrigin", "AWS::CloudFront::VpcOrigin").Properties["VpcOriginEndpointConfig"].(map[string]any)
	if origin["HTTPPort"] != 8080.0 || origin["OriginProtocolPolicy"] != "http-only" {
		t.Errorf("VPC origin = %v, want HTTP on 8080", origin)
	}
	arn, _ := origin["Arn"].(map[string]any)["Fn::Sub"].(string)
	if !strings.HasSuffix(arn, ":instance/${ServiceInstance}") {
		t.Errorf("VPC origin ARN = %q, want the service instance", arn)
	}
}

func TestNoIngressFromTheWholeInternet(t *testing.T) {
	tpl := loadTemplate(t)
	rules := tpl.ingressRules()
	if len(rules) == 0 {
		t.Fatal("found no ingress rules at all")
	}
	for where, rule := range rules {
		if rule["CidrIp"] == "0.0.0.0/0" || rule["CidrIpv6"] == "::/0" {
			t.Errorf("%s admits the whole internet: %v", where, rule)
		}
		if _, ok := rule["SourcePrefixListId"]; ok {
			t.Errorf("%s admits a prefix list: %v", where, rule)
		}
	}
	// The NAT takes traffic only from the private subnet.
	nat := tpl.resource(t, "NatSecurityGroup", "AWS::EC2::SecurityGroup").Properties["SecurityGroupIngress"].([]any)
	wantCidr := map[string]any{"Fn::GetAtt": []any{"PrivateSubnet", "CidrBlock"}}
	if len(nat) != 1 || !reflect.DeepEqual(nat[0].(map[string]any)["CidrIp"], wantCidr) {
		t.Errorf("NAT ingress = %v, want only the private subnet", nat)
	}
}

func TestServiceInstanceIsPrivate(t *testing.T) {
	tpl := loadTemplate(t)
	instance := tpl.resource(t, "ServiceInstance", "AWS::EC2::Instance")
	if instance.Properties["InstanceType"] != "t4g.micro" {
		t.Errorf("service instance type = %v, want t4g.micro", instance.Properties["InstanceType"])
	}
	nic := primaryInterface(t, instance)
	if nic["AssociatePublicIpAddress"] != false {
		t.Errorf("service AssociatePublicIpAddress = %v, want false", nic["AssociatePublicIpAddress"])
	}
	subnet := refName(t, nic["SubnetId"])
	if subnet != "PrivateSubnet" {
		t.Errorf("service subnet = %s, want PrivateSubnet", subnet)
	}
	if tpl.resource(t, subnet, "AWS::EC2::Subnet").Properties["MapPublicIpOnLaunch"] != false {
		t.Errorf("%s hands out public addresses", subnet)
	}
	if eips := tpl.ofType("AWS::EC2::EIP"); len(eips) > 0 {
		t.Errorf("template has elastic IPs %v; nothing should have a fixed public address", eips)
	}

	// The subnet's routes reach the internet only through the NAT instance, never the gateway.
	var tables []string
	for _, name := range tpl.ofType("AWS::EC2::SubnetRouteTableAssociation") {
		p := tpl.Resources[name].Properties
		if refName(t, p["SubnetId"]) == subnet {
			tables = append(tables, refName(t, p["RouteTableId"]))
		}
	}
	if len(tables) != 1 {
		t.Fatalf("%s route tables = %v, want one", subnet, tables)
	}
	var routes int
	for _, name := range tpl.ofType("AWS::EC2::Route") {
		p := tpl.Resources[name].Properties
		if refName(t, p["RouteTableId"]) != tables[0] {
			continue
		}
		routes++
		if _, ok := p["GatewayId"]; ok {
			t.Errorf("%s sends the private subnet to a gateway: %v", name, p)
		}
		if !reflect.DeepEqual(p["InstanceId"], ref("NatInstance")) {
			t.Errorf("%s = %v, want the NAT instance", name, p)
		}
	}
	if routes != 1 {
		t.Errorf("private routes = %d, want one default route through the NAT", routes)
	}
}

func TestNatInstance(t *testing.T) {
	tpl := loadTemplate(t)
	nat := tpl.resource(t, "NatInstance", "AWS::EC2::Instance").Properties
	if nat["InstanceType"] != "t4g.nano" || nat["SourceDestCheck"] != false {
		t.Errorf("NAT = %v %v, want a t4g.nano with the source/destination check off", nat["InstanceType"], nat["SourceDestCheck"])
	}
	want := map[string]any{"Fn::Base64": string(readFile(t, "nat-setup.sh"))}
	if !reflect.DeepEqual(nat["UserData"], want) {
		t.Error("the NAT instance's user data differs from nat-setup.sh; copy the script into template.json")
	}
}

func TestInstancesUseIMDSv2AndEncryptedDisks(t *testing.T) {
	tpl := loadTemplate(t)
	for _, name := range tpl.ofType("AWS::EC2::Instance") {
		p := tpl.Resources[name].Properties
		if md, _ := p["MetadataOptions"].(map[string]any); md["HttpTokens"] != "required" {
			t.Errorf("%s MetadataOptions = %v, want HttpTokens required", name, p["MetadataOptions"])
		}
		disks, _ := p["BlockDeviceMappings"].([]any)
		if len(disks) == 0 {
			t.Errorf("%s does not set its root disk", name)
		}
		for _, d := range disks {
			if ebs, _ := d.(map[string]any)["Ebs"].(map[string]any); ebs["Encrypted"] != true {
				t.Errorf("%s disk %v is not encrypted", name, d)
			}
		}
	}
}

func TestDataVolume(t *testing.T) {
	tpl := loadTemplate(t)
	volume := tpl.resource(t, "DataVolume", "AWS::EC2::Volume")
	p := volume.Properties
	if p["Encrypted"] != true || p["VolumeType"] != "gp3" || p["Size"] != 8.0 {
		t.Errorf("data volume = %v, want an encrypted 8 GB gp3", p)
	}
	if volume.DeletionPolicy != "Snapshot" {
		t.Errorf("data volume DeletionPolicy = %q, want Snapshot so deleting the stack keeps the data", volume.DeletionPolicy)
	}
	attachment := tpl.resource(t, "DataVolumeAttachment", "AWS::EC2::VolumeAttachment").Properties
	if refName(t, attachment["InstanceId"]) != "ServiceInstance" || refName(t, attachment["VolumeId"]) != "DataVolume" {
		t.Errorf("attachment = %v, want DataVolume on ServiceInstance", attachment)
	}
}

func TestSnapshotsKeepSevenDays(t *testing.T) {
	tpl := loadTemplate(t)
	_, policy := tpl.only(t, "AWS::DLM::LifecyclePolicy")
	if policy.Properties["State"] != "ENABLED" {
		t.Errorf("snapshot policy state = %v", policy.Properties["State"])
	}
	details := policy.Properties["PolicyDetails"].(map[string]any)
	if !reflect.DeepEqual(details["ResourceTypes"], []any{"VOLUME"}) {
		t.Errorf("snapshot policy resource types = %v, want VOLUME", details["ResourceTypes"])
	}
	schedules := details["Schedules"].([]any)
	if len(schedules) != 1 {
		t.Fatalf("schedules = %v, want one", schedules)
	}
	s := schedules[0].(map[string]any)
	create, retain := s["CreateRule"].(map[string]any), s["RetainRule"].(map[string]any)
	if create["Interval"] != 24.0 || create["IntervalUnit"] != "HOURS" {
		t.Errorf("create rule = %v, want every 24 hours", create)
	}
	if !reflect.DeepEqual(retain, map[string]any{"Count": 7.0}) {
		t.Errorf("retain rule = %v, want the last 7", retain)
	}
	// The policy finds the data volume by its tags.
	volumeTags := tpl.resource(t, "DataVolume", "AWS::EC2::Volume").Properties["Tags"].([]any)
	for _, tag := range details["TargetTags"].([]any) {
		if !slices.ContainsFunc(volumeTags, func(v any) bool { return reflect.DeepEqual(v, tag) }) {
			t.Errorf("snapshot policy targets tag %v, which the data volume lacks", tag)
		}
	}
}

func TestDeployBucketIsPrivateAndEncrypted(t *testing.T) {
	tpl := loadTemplate(t)
	name, bucket := tpl.only(t, "AWS::S3::Bucket")
	rules := bucket.Properties["BucketEncryption"].(map[string]any)["ServerSideEncryptionConfiguration"].([]any)
	if len(rules) != 1 || rules[0].(map[string]any)["ServerSideEncryptionByDefault"] == nil {
		t.Errorf("bucket encryption = %v", rules)
	}
	want := map[string]any{"BlockPublicAcls": true, "BlockPublicPolicy": true, "IgnorePublicAcls": true, "RestrictPublicBuckets": true}
	if got := bucket.Properties["PublicAccessBlockConfiguration"]; !reflect.DeepEqual(got, want) {
		t.Errorf("public access block = %v, want %v", got, want)
	}
	_, policy := tpl.only(t, "AWS::S3::BucketPolicy")
	if refName(t, policy.Properties["Bucket"]) != name {
		t.Fatalf("bucket policy is for %v", policy.Properties["Bucket"])
	}
	statements := policy.Properties["PolicyDocument"].(map[string]any)["Statement"].([]any)
	for _, s := range statements {
		if s.(map[string]any)["Effect"] != "Deny" {
			t.Errorf("bucket policy grants access: %v", s)
		}
	}
}

func TestCloudFront(t *testing.T) {
	tpl := loadTemplate(t)
	_, dist := tpl.only(t, "AWS::CloudFront::Distribution")
	config := dist.Properties["DistributionConfig"].(map[string]any)
	behavior := config["DefaultCacheBehavior"].(map[string]any)
	if v := behavior["ViewerProtocolPolicy"]; v != "https-only" && v != "redirect-to-https" {
		t.Errorf("viewer protocol policy = %v, want HTTPS", v)
	}
	if behavior["CachePolicyId"] != cachingDisabled {
		t.Errorf("cache policy = %v, want CachingDisabled", behavior["CachePolicyId"])
	}
	if behavior["OriginRequestPolicyId"] != allViewerExceptHostHeader {
		t.Errorf("origin request policy = %v, want AllViewerExceptHostHeader (forwards Authorization)", behavior["OriginRequestPolicyId"])
	}
	var methods []string
	for _, m := range behavior["AllowedMethods"].([]any) {
		methods = append(methods, m.(string))
	}
	slices.Sort(methods)
	if all := []string{"DELETE", "GET", "HEAD", "OPTIONS", "PATCH", "POST", "PUT"}; !slices.Equal(methods, all) {
		t.Errorf("allowed methods = %v, want %v", methods, all)
	}
	if _, ok := behavior["ForwardedValues"]; ok {
		t.Error("the behavior uses legacy ForwardedValues alongside the policies")
	}
	if len(tpl.ofType("AWS::CloudFront::Function")) > 0 || behavior["FunctionAssociations"] != nil {
		t.Error("nothing should rewrite requests on their way to the service")
	}

	origins := config["Origins"].([]any)
	if len(origins) != 1 {
		t.Fatalf("origins = %v, want one", origins)
	}
	origin := origins[0].(map[string]any)
	if origin["Id"] != behavior["TargetOriginId"] {
		t.Errorf("the behavior targets %v, not the origin %v", behavior["TargetOriginId"], origin["Id"])
	}
	vpc, _ := origin["VpcOriginConfig"].(map[string]any)
	if !reflect.DeepEqual(vpc["VpcOriginId"], map[string]any{"Fn::GetAtt": []any{"VpcOrigin", "Id"}}) {
		t.Errorf("origin = %v, want the VPC origin", origin)
	}
	// The feed pings every 15 seconds, inside the 30-second read timeout; a completion timeout
	// would cut every feed off.
	if vpc["OriginReadTimeout"] != 30.0 {
		t.Errorf("origin read timeout = %v, want 30", vpc["OriginReadTimeout"])
	}
	if _, ok := origin["ResponseCompletionTimeout"]; ok {
		t.Error("the origin sets a response completion timeout, which would end the feeds")
	}
}

func TestBudgetIs25DollarsAMonth(t *testing.T) {
	tpl := loadTemplate(t)
	_, budget := tpl.only(t, "AWS::Budgets::Budget")
	b := budget.Properties["Budget"].(map[string]any)
	if b["BudgetType"] != "COST" || b["TimeUnit"] != "MONTHLY" {
		t.Errorf("budget = %v, want a monthly cost budget", b)
	}
	if want := map[string]any{"Amount": 25.0, "Unit": "USD"}; !reflect.DeepEqual(b["BudgetLimit"], want) {
		t.Errorf("budget limit = %v, want %v", b["BudgetLimit"], want)
	}
	type alarm struct {
		kind      string
		threshold float64
	}
	var alarms []alarm
	for _, n := range budget.Properties["NotificationsWithSubscribers"].([]any) {
		n := n.(map[string]any)
		note := n["Notification"].(map[string]any)
		if note["ThresholdType"] != "PERCENTAGE" || note["ComparisonOperator"] != "GREATER_THAN" {
			t.Errorf("notification = %v, want a percentage above the limit", note)
		}
		want := []any{map[string]any{"SubscriptionType": "EMAIL", "Address": ref("AlertEmail")}}
		if !reflect.DeepEqual(n["Subscribers"], want) {
			t.Errorf("subscribers = %v, want the AlertEmail parameter", n["Subscribers"])
		}
		alarms = append(alarms, alarm{note["NotificationType"].(string), note["Threshold"].(float64)})
	}
	if want := []alarm{{"ACTUAL", 80}, {"FORECASTED", 100}}; !slices.Equal(alarms, want) {
		t.Errorf("alarms = %v, want %v", alarms, want)
	}
	email := tpl.Parameters["AlertEmail"]
	if _, ok := email["Default"]; ok || email["NoEcho"] != true {
		t.Errorf("AlertEmail = %v, want no default and NoEcho", email)
	}
}

// TestInstanceRolesAreLeastPrivilege checks the roles the instances run with: AWS's Systems
// Manager core policy, plus only named actions on named resources.
func TestInstanceRolesAreLeastPrivilege(t *testing.T) {
	tpl := loadTemplate(t)
	ssmCore := []any{map[string]any{"Fn::Sub": "arn:${AWS::Partition}:iam::aws:policy/AmazonSSMManagedInstanceCore"}}
	instances := tpl.ofType("AWS::EC2::Instance")
	if len(instances) != 2 {
		t.Fatalf("instances = %v, want the service and the NAT", instances)
	}
	for _, name := range instances {
		profile := tpl.resource(t, refName(t, tpl.Resources[name].Properties["IamInstanceProfile"]), "AWS::IAM::InstanceProfile")
		roles := profile.Properties["Roles"].([]any)
		if len(roles) != 1 {
			t.Fatalf("%s profile roles = %v", name, roles)
		}
		roleName := refName(t, roles[0])
		role := tpl.resource(t, roleName, "AWS::IAM::Role").Properties
		if !reflect.DeepEqual(role["ManagedPolicyArns"], ssmCore) {
			t.Errorf("%s managed policies = %v, want only AmazonSSMManagedInstanceCore", roleName, role["ManagedPolicyArns"])
		}
		policies, _ := role["Policies"].([]any)
		for _, p := range policies {
			for _, s := range p.(map[string]any)["PolicyDocument"].(map[string]any)["Statement"].([]any) {
				for _, problem := range statementProblems(s.(map[string]any)) {
					t.Errorf("%s: %s", roleName, problem)
				}
			}
		}
	}
	// The service host may read its releases and nothing else from S3.
	statements := tpl.Resources["ServiceRole"].Properties["Policies"].([]any)[0].(map[string]any)["PolicyDocument"].(map[string]any)["Statement"].([]any)
	want := map[string]any{"Effect": "Allow", "Action": "s3:GetObject", "Resource": map[string]any{"Fn::Sub": "${DeployBucket.Arn}/releases/*"}}
	if len(statements) != 1 || !reflect.DeepEqual(statements[0], want) {
		t.Errorf("service role statements = %v, want %v", statements, want)
	}
}

// statementProblems lists what makes a policy statement too broad: a wildcard or missing action,
// a wildcard or missing resource, or NotAction/NotResource.
func statementProblems(s map[string]any) []string {
	var problems []string
	for _, key := range []string{"NotAction", "NotResource"} {
		if _, ok := s[key]; ok {
			problems = append(problems, fmt.Sprintf("uses %s: %v", key, s))
		}
	}
	for _, a := range list(s["Action"]) {
		if a, _ := a.(string); a == "" || strings.Contains(a, "*") {
			problems = append(problems, fmt.Sprintf("allows the action %q", a))
		}
	}
	for _, r := range list(s["Resource"]) {
		if r == "*" || r == nil {
			problems = append(problems, fmt.Sprintf("allows %v on every resource", s["Action"]))
		}
	}
	return problems
}

// list returns a policy field that may be one value or a list of them as a list.
func list(v any) []any {
	if l, ok := v.([]any); ok {
		return l
	}
	return []any{v}
}

func TestStatementProblemsCatchesWildcards(t *testing.T) {
	for _, s := range []map[string]any{
		{"Effect": "Allow", "Action": "s3:*", "Resource": "arn:aws:s3:::b/*"},
		{"Effect": "Allow", "Action": []any{"s3:GetObject", "*"}, "Resource": "arn:aws:s3:::b/*"},
		{"Effect": "Allow", "Action": "s3:GetObject", "Resource": "*"},
		{"Effect": "Allow", "Action": "s3:GetObject", "Resource": []any{"arn:aws:s3:::b/*", "*"}},
		{"Effect": "Allow", "NotAction": "iam:*", "Resource": "arn:aws:s3:::b/*"},
		{"Effect": "Allow", "Action": "s3:GetObject"},
	} {
		if len(statementProblems(s)) == 0 {
			t.Errorf("statementProblems passed %v", s)
		}
	}
	ok := map[string]any{"Effect": "Allow", "Action": []any{"s3:GetObject"}, "Resource": "arn:aws:s3:::b/releases/*"}
	if problems := statementProblems(ok); len(problems) > 0 {
		t.Errorf("statementProblems(%v) = %v, want none", ok, problems)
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

// TestDeployScriptMatchesTemplate checks that deploy.sh reads only outputs the template has and
// sets only parameters it has.
func TestDeployScriptMatchesTemplate(t *testing.T) {
	tpl := loadTemplate(t)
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
	for _, name := range used(`\$\(output ([A-Za-z]+)\)`) {
		if _, ok := tpl.Outputs[name]; !ok {
			t.Errorf("deploy.sh reads the output %s, which the template lacks", name)
		}
	}
	for _, name := range append(used(`"([A-Z][A-Za-z]+)=\$`), used(`\$\(parameter ([A-Za-z]+)\)`)...) {
		if _, ok := tpl.Parameters[name]; !ok {
			t.Errorf("deploy.sh sets the parameter %s, which the template lacks", name)
		}
	}
}

func TestWorkflow(t *testing.T) {
	wf := string(readFile(t, workflowPath))
	for _, want := range []string{
		"  push:\n    branches: [master]\n    paths:\n",
		"      - internal/cloud/**\n",
		"      - cmd/guild-cloud/**\n",
		"      - deploy/cloud/**\n",
		"      - .github/workflows/cloud-deploy.yml\n",
		"  workflow_dispatch:\n",
		"  group: guild-cloud-deploy\n  cancel-in-progress: false\n",
		"permissions:\n  contents: read\n\n",
		"  AWS_REGION: us-east-2\n",
		"run: go test ./internal/cloud/... ./cmd/guild-cloud/... ./deploy/...\n",
		"aws-access-key-id: ${{ secrets.AWS_ACCESS_KEY }}\n",
		"aws-secret-access-key: ${{ secrets.AWS_ACCESS_KEY_SECRET }}\n",
		"role-to-assume: ${{ vars.AWS_ROLE_ARN }}\n",
		"GUILD_CLOUD_ALERT_EMAIL: ${{ vars.GUILD_CLOUD_ALERT_EMAIL }}\n",
		`run: deploy/cloud/aws/deploy.sh "$SHA" dist/guild-cloud`,
	} {
		if !strings.Contains(wf, want) {
			t.Errorf("cloud-deploy.yml lacks %q", want)
		}
	}
	// Only the role job may ask for an OIDC token, and the deploy jobs need the tests to pass.
	if n := strings.Count(wf, "id-token: write"); n != 1 {
		t.Errorf("id-token: write appears %d times, want once (the role job)", n)
	}
	if n := strings.Count(wf, "    needs: build\n"); n != 2 {
		t.Errorf("%d jobs need the build job, want both deploy jobs", n)
	}
}

package tfplan

import "testing"

const planJSONDoc = `{"format_version":"1.2","resource_changes":[
 {"address":"aws_s3_bucket.logs","change":{"actions":["create"]}},
 {"address":"aws_instance.web","change":{"actions":["update"]}},
 {"address":"aws_db_instance.main","change":{"actions":["delete","create"]}},
 {"address":"aws_iam_user.old","change":{"actions":["delete"]}},
 {"address":"aws_vpc.main","change":{"actions":["no-op"]}},
 {"address":"aws_eip.x","change":{"actions":["create"],"importing":{"id":"eip-1"}}},
 {"address":"aws_x.y","change":{"actions":["teleport"]}}]}`

func TestParseJSON(t *testing.T) {
	p, err := ParseJSON([]byte(planJSONDoc))
	if err != nil {
		t.Fatal(err)
	}
	if p.Add != 2 || p.Change != 1 || p.Replace != 1 || p.Destroy != 2 || p.Import != 1 || len(p.Destroyed) != 3 {
		t.Fatalf("%+v", p)
	}
	if _, err := ParseJSON([]byte(`{"hello":1}`)); err == nil {
		t.Error("want an error for JSON that is not a plan")
	}
	if p, _ := ParseJSON([]byte(`{"format_version":"1.2","errored":true}`)); !p.Failed {
		t.Error("errored plan should be Failed")
	}
}

func TestParseText(t *testing.T) {
	cases := []struct {
		name, text                    string
		add, change, destroy, replace int
		failed, none                  bool
	}{
		{name: "simple", text: "Plan: 1 to add, 2 to change, 0 to destroy.", add: 1, change: 2},
		{name: "two projects", text: "dir: a\nPlan: 1 to add, 0 to change, 1 to destroy.\n---\ndir: b\nPlan: 2 to import, 0 to add, 3 to change, 0 to destroy.", add: 1, change: 3, destroy: 1},
		{name: "replace", text: "  # aws_db_instance.main must be replaced\n-/+ resource \"aws_db_instance\" \"main\" {\nPlan: 1 to add, 0 to change, 1 to destroy.", replace: 1},
		{name: "no changes", text: "No changes. Your infrastructure matches the configuration."},
		{name: "error", text: "**Plan Error**\n```\nError: Invalid reference\n```", failed: true},
		{name: "plan error without marker", text: "Ran Plan for dir: `a`\n```\nError: Invalid reference\n```", failed: true},
		{name: "apply output", text: "Ran Apply for dir: `a`\nError: timeout\nApply complete! Resources: 1 added, 0 changed, 0 destroyed.", none: true},
		{name: "chatter", text: "looks good to me", none: true},
	}
	for _, c := range cases {
		p := ParseText(c.text)
		if c.none {
			if p != nil {
				t.Errorf("%s: want nil, got %+v", c.name, p)
			}
			continue
		}
		if p == nil || p.Add != c.add || p.Change != c.change || p.Destroy != c.destroy || p.Replace != c.replace || p.Failed != c.failed {
			t.Errorf("%s: %+v", c.name, p)
		}
	}
}

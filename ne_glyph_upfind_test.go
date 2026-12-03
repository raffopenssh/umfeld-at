package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestGlyphUploadPlan: where uploaded outlines go in the selection (upPlan, pure) and the
// find-box rules around it — every file its own member, several files combine, the add box
// joins by its joiner, an edited member is replaced in place; no "replace" prompt anywhere.
func TestGlyphUploadPlan(t *testing.T) {
	if strings.Contains(neGlyphScript, `'replace `) || strings.Contains(neGlyphUploadJS, `'replace `) {
		t.Fatal("the find box must not prompt 'replace …': replacing is typing over the selection's text")
	}
	if !strings.Contains(neGlyphUploadBtn, `class="gt-uf" multiple`) {
		t.Fatal("the file input takes several files")
	}
	if regexp.MustCompile(`\.(ty|add) \.gt-s \.gt-u[^{]*\{display:none`).MatchString(neGlyphUploadCSS) {
		t.Fatal("the paper clip stays while a text is typed and in the add box")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	fn := regexp.MustCompile(`(?m)^function upPlan\(.*$`).FindString(neGlyphUploadJS)
	if fn == "" {
		t.Fatal("upPlan not found")
	}
	p := filepath.Join(t.TempDir(), "up.js")
	if err := os.WriteFile(p, []byte(fn+"\n"+glyphUploadPlanHarness), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, p).CombinedOutput(); err != nil {
		t.Fatalf("upPlan: %v\n%s", err, out)
	}
}

const glyphUploadPlanHarness = `
var assert=require('assert'),S=function(l){return l.map(function(m){return(m.op||'')+m.t+':'+m.c}).join(' ')};
/* no selection in the add box: one file is the selection, several combine */
assert.strictEqual(S(upPlan(null,'u',null,['a'],50)),'uadm:a');
assert.strictEqual(S(upPlan(null,'i',null,['a','b','c'],50)),'uadm:a uadm:b uadm:c');
/* the add box: the first joins by the joiner, the rest of the files join it */
var had=[{t:'kg',c:'61115',op:''},{t:'adm',c:'601',op:'i'}];
assert.strictEqual(S(upPlan(had,'d',null,['a','b'],50)),'kg:61115 iadm:601 dadm:a uadm:b');
assert.strictEqual(S(upPlan([had[0]],'',null,['a'],50)),'kg:61115 uadm:a');
/* an edited member is replaced where it stands and keeps its sign */
assert.strictEqual(S(upPlan(had,'u',{t:'adm',c:'601'},['a','b'],50)),'kg:61115 iadm:a uadm:b');
/* a single selection being "edited" is the add box */
assert.strictEqual(S(upPlan([had[0]],'u',{t:'kg',c:'61115'},['a'],50)),'kg:61115 uadm:a');
/* the cap */
assert.strictEqual(upPlan(had,'u',null,['a','b','c'],4).length,4);
assert.strictEqual(had.length,2);
`

package engine

import "testing"

func TestNumberEditing(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<form id=f><input id=i name=q type=number step=any placeholder=amount></form>
<script>i.oninput = () => log(i.value + "/" + i.validity.badInput)</script>`)
	tp.click("i")
	for _, tc := range []struct{ keys, values, submitted string }{
		{"-42", `["/true","-4/false","-42/false"]`, "-42"},
		{"-.5", `["/true","/true","-.5/false"]`, "-.5"},
		{"1e3", `["1/false","/true","1e3/false"]`, "1e3"},
		{"4-2", `["4/false","/true","/true"]`, ""},
	} {
		evalJS(tp, `(L=[],i.value="")`)
		tp.typeText(tc.keys)
		wantJS(t, tp, "L", tc.values)
		tp.do(func(d *Doc) {
			entries := formData(d.ds.doc.GetElementByID("f"), nil)
			if len(entries) != 1 || entries[0].value != tc.submitted {
				t.Errorf("%s submitted %+v", tc.keys, entries)
			}
		})
	}
	wantJS(t, tp, `[i.checkValidity(),i.matches(":placeholder-shown")]`, `[false,false]`)
	tp.key("Backspace", 0)
	tp.key("Backspace", 0)
	wantJS(t, tp, `i.value`, `"4"`)
}

func TestNumberEditingPaste(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<input id=i type=number>`)
	cb := setKeymap(tp, keymapMac)
	tp.click("i")
	tp.typeText("-4")
	tp.key("Backspace", 0)
	wantJS(t, tp, `[i.value,i.validity.badInput]`, `["",true]`)
	tp.key("Backspace", 0)
	wantJS(t, tp, `[i.value,i.validity.badInput]`, `["",false]`)
	tp.do(func(*Doc) { cb.s = "-1e" })
	tp.key("v", mCmd)
	tp.typeText("3")
	wantJS(t, tp, "i.value", `"-1e3"`)
	tp.key("Backspace", 0)
	evalJS(tp, `i.value=""`)
	tp.typeText("7")
	wantJS(t, tp, "i.value", `"7"`)
}

func TestNumberEditingCommit(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<input id=i type=number placeholder=n><input id=j>
<script>i.onchange=()=>log(i.value+"/"+i.validity.badInput)</script>`)
	tp.click("i")
	tp.typeText("-42")
	tp.key("Enter", 0)
	tp.click("j")
	wantJS(t, tp, "L", `["-42/false"]`)
	evalJS(tp, `(i.focus(),i.value="")`)
	tp.typeText("4-2")
	wantJS(t, tp, `[i.value,i.validity.badInput,i.matches(":invalid")]`, `["",true,true]`)
	tp.key("Enter", 0)
	wantJS(t, tp, `i.validity.badInput`, "true")
	wantJS(t, tp, `(i.blur(),[i.value,i.validity.badInput,i.matches(":placeholder-shown")])`, `["",true,false]`)
	evalJS(tp, `i.focus()`)
	tp.key("Backspace", 0)
	tp.key("Backspace", 0)
	wantJS(t, tp, "i.value", `"4"`)
	tp.typeText("e")
	tp.key("Tab", 0)
	wantJS(t, tp, `[document.activeElement===j,i.validity.badInput,i.matches(":invalid")]`, `[true,true,true]`)
	evalJS(tp, "i.focus()")
	tp.typeText("2")
	wantJS(t, tp, "i.value", `"4e2"`)
}

func TestEditingTrimmedInputs(t *testing.T) {
	t.Parallel()
	for _, typ := range []string{"email", "url"} {
		tp := loadPage(t, `<input id=i type=`+typ+`>`)
		tp.click("i")
		tp.typeText("a ")
		wantJS(t, tp, "i.value", `"a"`)
		tp.typeText("b ")
		wantJS(t, tp, "i.value", `"a b"`)
		evalJS(tp, "(i.blur(),i.focus())")
		tp.typeText("c")
		wantJS(t, tp, "i.value", `"a bc"`)
	}
}

func TestNumberEditingSubmit(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<form id=f><input type=number name=q id=i><button id=b>Submit</button></form>
<script>
i.onblur=()=>log("blur "+i.validity.badInput)
i.oninvalid=()=>log(i.validationMessage)
f.onsubmit=e=>{e.preventDefault();log("submit "+i.value)}
</script>`)
	tp.click("i")
	tp.typeText("4-2")
	tp.click("b")
	wantJS(t, tp, "L", `["blur true","Please enter a valid value."]`)
	wantJS(t, tp, `[document.activeElement===i,i.validity.badInput,i.value]`, `[true,true,""]`)
	checkNumberMessage(t, tp, "Please enter a valid value.")
	evalJS(tp, "(L=[],i.required=true)")
	tp.key("Enter", 0)
	wantJS(t, tp, "L", `["Please enter a valid value."]`)
	evalJS(tp, "(L=[],i.select())")
	tp.typeText("42")
	checkNumberMessage(t, tp, "")
	tp.click("b")
	wantJS(t, tp, "L", `["blur false","submit 42"]`)
}

func TestNumberEditingSameType(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<input type=number id=i><script>
i.oninput=()=>{i.type="number"; i.setAttribute("type","NUMBER")}
</script>`)
	tp.click("i")
	tp.typeText("-")
	wantJS(t, tp, "i.validity.badInput", "true")
	tp.typeText("42")
	wantJS(t, tp, "i.value", `"-42"`)
}

func TestNumberEditingMaxLength(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<input type=number maxlength=1 id=i>`)
	tp.click("i")
	tp.typeText("-42")
	wantJS(t, tp, "i.value", `"-42"`)
}

func checkNumberMessage(t *testing.T, tp *testPage, want string) {
	t.Helper()
	tp.do(func(d *Doc) {
		ds := d.ds
		n := ds.doc.GetElementByID("i")
		g, ok := ds.fieldGeometry(n)
		if !ok || ds.in.validation != want || ds.validationRect(n, g.content).Empty() != (want == "") {
			t.Errorf("validation message %q, want %q", ds.in.validation, want)
		}
	})
}

func TestNumberEditingWithoutScript(t *testing.T) {
	t.Parallel()
	s := newServer(t, map[string]string{"/p": `<form><input type=number id=i name=q><input type=submit id=b></form>`})
	tp := newTestPage(t, false)
	tp.load(s.URL + "/p")
	tp.click("i")
	tp.typeText("1e")
	tp.click("b")
	checkNumberMessage(t, tp, "Please enter a valid value.")
	tp.do(func(d *Doc) {
		n := d.ds.doc.GetElementByID("i")
		if d.ds.doc.Focused() != n || n.EditText() != "1e" || !n.BadInput() {
			t.Error("submit lost invalid input")
		}
	})
}

func TestNumberEditingReportValidity(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<form id=f><input id=i type=number></form>`)
	tp.click("i")
	tp.typeText("-")
	wantJS(t, tp, `i.checkValidity()`, "false")
	checkNumberMessage(t, tp, "")
	wantJS(t, tp, `(i.oninvalid=e=>e.preventDefault(),f.reportValidity())`, "false")
	checkNumberMessage(t, tp, "")
	wantJS(t, tp, `(i.oninvalid=null,i.setCustomValidity("Check amount"),i.reportValidity())`, "false")
	checkNumberMessage(t, tp, "Check amount")
	evalJS(tp, `i.value=""`)
	checkNumberMessage(t, tp, "")
}

func TestSelectVisibleEdit(t *testing.T) {
	t.Parallel()
	for _, typ := range []string{"url", "email"} {
		tp := loadPage(t, `<input id=i type=`+typ+`>`)
		tp.click("i")
		tp.typeText("  abc")
		evalJS(tp, "i.select()")
		tp.typeText("x")
		wantJS(t, tp, "i.value", `"x"`)
	}
}

func TestNumberEditingValidationPaint(t *testing.T) {
	t.Parallel()
	tp := loadPage(t, `<form><input type=number id=i></form>`)
	tp.click("i")
	tp.typeText("1e")
	tp.key("Enter", 0)
	checkNumberMessage(t, tp, "Please enter a valid value.")
	var x, y int
	tp.do(func(d *Doc) {
		ds := d.ds
		n := ds.doc.GetElementByID("i")
		g, _ := ds.fieldGeometry(n)
		box := ds.validationRect(n, g.content)
		x, y = int(box.Min.X)+3, int(box.Min.Y)+3
	})
	img, err := tp.Snapshot(false)
	if err != nil {
		t.Fatal(err)
	}
	tp.key("Escape", 0)
	after, err := tp.Snapshot(false)
	if err != nil {
		t.Fatal(err)
	}
	if img.RGBAAt(x, y) == after.RGBAAt(x, y) {
		t.Error("expected a visible validation message until Escape")
	}
	wantJS(t, tp, "i.validity.badInput", "true")
}

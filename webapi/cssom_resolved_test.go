package webapi_test

import "testing"

func TestResolvedCSSOMEnumeration(t *testing.T) {
	e := newEnv(t, `<div style="--z:red;--A:blue"><div id=x style="--bad:var(--missing);--a:green"></div></div>`)
	check(t, e,
		`var x = document.getElementById("x"), s = getComputedStyle(x), names = Array.from(s);
		names.includes("inline-size") && !names.includes("margin-block") && !names.includes("-webkit-transform")`, "true",
		`names.slice(-3).join()`, "--A,--a,--z",
		`names.slice(0,-3).every((n,i) => !i || (n.startsWith("-") === names[i-1].startsWith("-") ? n > names[i-1] : n.startsWith("-")))`, "true",
		`x.style.setProperty("--Z","42"); [s.length-names.length,s.item(s.length-3),s[s.length-3],s.getPropertyValue("--Z")].join()`, "1,--Z,--Z,42",
		`x.remove(); [s.length,s.item(0),s.width].join()`, "0,,",
	)
}

func TestResolvedCSSOMLogical(t *testing.T) {
	e := newEnv(t, `<div style="width:200px;height:80px"><div id=x style="width:50%;height:25%;margin:5% 10% 5% 20%;padding:5%;direction:rtl;position:relative;right:10%;font-size:10px;color:#1234"></div></div>`)
	check(t, e,
		`var x = document.getElementById("x"), s = getComputedStyle(x);
		[s.inlineSize,s.blockSize,s.getPropertyValue("WIDTH"),s.getPropertyValue("-webkit-margin-start")].join()`, "100px,20px,100px,20px",
		`[s.getPropertyValue("MARGIN-INLINE"),s.paddingBlock,s.insetInline,s.getPropertyValue("PADDING")].join()`, "20px 40px,10px,20px -20px,10px",
		`x.style.display="none"; [s.inlineSize,s.marginInline,s.paddingBlock,s.insetInline,s.lineHeight,s.color].join("|")`, "50%|10% 20%|5%|10% auto|normal|rgba(17, 34, 51, 0.267)",
		`x.style.cssText="writing-mode:vertical-rl;width:50%;height:25%;font:10px/1.5 serif;padding-top:2em"; [s.inlineSize,s.blockSize,s.lineHeight,s.paddingTop].join()`, "20px,100px,15px,20px",
	)
}

func TestResolvedCSSOMPseudo(t *testing.T) {
	e := newEnv(t, `<div id=x style="width:200px;color:red;--v:1"></div>`)
	check(t, e,
		`var x=document.getElementById("x"), b=getComputedStyle(x,":before"); [b.color,b.width,b.getPropertyValue("--v")].join("|")`, "rgb(255, 0, 0)|auto|1",
		`var st=document.createElement("style"); st.textContent="#x::before{content:'a';display:block;width:50%;padding:5%}"; document.head.appendChild(st);
		[b.width,b.paddingInline,getComputedStyle(x,"::bef\\ore").width,getComputedStyle(x,"::before ").length].join()`, "100px,10px,100px,0",
		`x.style.display="none"; [b.width,b.paddingInline].join()`, "50%,5%",
	)
}

func TestResolvedCSSOMFrame(t *testing.T) {
	e := newEnv(t, `<iframe id=f></iframe>`)
	child := newEnv(t, `<style>#x{color:blue;width:50%}</style><div style="width:246px"><div id=x></div></div>`)
	child.W.SetFrameParent(e.W, e.Doc.GetElementByID("f"))
	e.W.Global().DefineDataProperty("target", e.W.Wrap(child.Doc.GetElementByID("x")), true, true, true)
	check(t, e,
		`var s=getComputedStyle(target); [s.width,s.color].join("|")`, "123px|rgb(0, 0, 255)",
		`target.parentNode.style.width="120px"; s.width`, "60px",
		`document.getElementById("f").style.display="none"; [s.length,s.color].join()`, "0,",
		`document.getElementById("f").style.display="block"; s.width`, "60px",
	)
}

func TestResolvedCSSOMSerialization(t *testing.T) {
	e := newEnv(t, `<div id=x style='font:italic 10px/1.5 "New Century Schoolbook", "21st Century";animation-name:"multi word", "initial";border:solid 1px red'></div>`)
	check(t, e,
		`var x=document.getElementById("x"), s=getComputedStyle(x); s.fontFamily`, `New Century Schoolbook, "21st Century"`,
		`s.getPropertyValue("font")`, `italic 10px / 15px New Century Schoolbook, "21st Century"`,
		`s.animationName`, `multi\ word, "initial"`,
		`x.style.fontFamily='"A  B", "foo, bar"'; s.fontFamily`, `"A  B", "foo, bar"`,
		`s.border`, "1px solid rgb(255, 0, 0)",
		`x.style.borderLeftColor="green"; s.border`, "",
	)
}

func TestResolvedCSSOMFlatTree(t *testing.T) {
	e := newEnv(t, `<div id=h><div><span id=x style="color:red"></span></div></div>`)
	check(t, e,
		`var s=getComputedStyle(document.getElementById("x")), root=document.getElementById("h").attachShadow({mode:"open"}); [s.length,s.color].join()`, "0,",
		`root.innerHTML="<slot></slot>"; s.color`, "rgb(255, 0, 0)",
	)
}

func TestResolvedCSSOMHighlight(t *testing.T) {
	e := newEnv(t, `<style>#x::highlight(mark){color:red}#x::highlight(Mark){color:blue}#x::-webkit-unknown{color:green}</style><div id=x></div>`)
	check(t, e,
		`var x=document.getElementById("x"); getComputedStyle(x,"::highlight(mark)").color`, "rgb(255, 0, 0)",
		`getComputedStyle(x,"::highlight( M\\61rk ").color`, "rgb(0, 0, 255)",
		`["::highlight()","::highlight(1)","::highlight(a b)","::highlight","::unknown"].every(p=>getComputedStyle(x,p).length===0)`, "true",
	)
}

package engine

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestWebDriverClone(t *testing.T) {
	t.Parallel()
	p := NewPage(Config{Width: 320, Height: 240, WebDriver: true, ScriptingEnabled: true})
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	run := func(body string) (string, error) { return p.WebDriverScript(ctx, "w-", body, nil, false) }
	for _, body := range []string{
		"return {toJSON(){throw Error()}}",
		"return {get toJSON(){throw Error()}}",
		"return {get value(){throw Error()}}",
		"return Object.defineProperty([],0,{get(){throw Error()}})",
		"return new Proxy({}, {ownKeys(){throw Error()}})",
		"let a=[]; a.push(a); return a",
		"let a={}; for(let i=0;i<65;i++)a={a};return a",
		"return Array(200001).fill(0)",
		"return Array(1000).fill(Array(201).fill(0))",
		"return new Proxy([], {get(t,k){if(k==='length')throw Error()}})",
		"return {toJSON(){return this}}",
		"return ['a'.repeat(2100000),'b'.repeat(2100000)]",
		"return 'x'.repeat(4194304)",
	} {
		if got, err := run(body); err == nil || ctx.Err() != nil {
			t.Errorf("%s: got %.80q, %v", body, got, err)
		}
	}
	for body, want := range map[string]string{
		"return (function(){return arguments})(1,2)":         "[1,2]",
		"let x=[1];return [x,x]":                             "[[1],[1]]",
		"return {toJSON(){return [1,2]}}":                    "[1,2]",
		"return new Proxy([1,2],{})":                         "[1,2]",
		"return {length:2,[Symbol.toStringTag]:'Arguments'}": `{"length":2}`,
		"return {x:undefined}":                               `{"x":null}`,
	} {
		if got, err := run(body); err != nil || got != want {
			t.Errorf("%s: got %.80q, %v", body, got, err)
		}
	}
	got, err := run("return [document.querySelectorAll('html'),document.getElementsByTagName('html'),[document.documentElement]]")
	var lists [][]map[string]string
	if err != nil || json.Unmarshal([]byte(got), &lists) != nil || len(lists) != 3 {
		t.Fatalf("collections: %.200s, %v", got, err)
	}
	for _, list := range lists {
		if len(list) != 1 || list[0][WebDriverElement] == "" || list[0][WebDriverElement] != lists[0][0][WebDriverElement] {
			t.Fatalf("references: %s", got)
		}
	}
}

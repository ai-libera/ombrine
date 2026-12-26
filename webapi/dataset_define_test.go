package webapi_test

import (
	"testing"

	"browser/webapi/webapitest"
)

func TestDatasetDefineOwnProperty(t *testing.T) {
	e := webapitest.New(t, `<!doctype html><body><div id="a" data-x="1"></div></body>`, webapitest.Options{})
	defer e.W.Close()

	// Matches testdata/oracle/dom/dataset-define-accessor.html and WPT
	// webidl/ecmascript-binding/legacy-platform-object/DefineOwnProperty.html.
	e.Expect(`(function(){
		var el = document.getElementById('a');
		var ds = el.dataset;
		var out = [];
		try {
			Object.defineProperty(ds, 'acc', { get: function(){ return 1; } });
			out.push('ok');
		} catch (e) {
			out.push(e.name);
		}
		out.push(Object.keys(ds).join(','));
		out.push(String(Reflect.defineProperty(ds, 'acc2', { get: function(){ return 1; } })));
		out.push(String(Reflect.defineProperty(ds, 'acc3', { set: function(){} })));
		out.push(Object.keys(ds).join(','));
		out.push(String(el.hasAttribute('data-acc2')));

		// Generic descriptors ({}, {configurable: true}, {enumerable: true})
		// are not data descriptors: WebIDL §3.9.3 requires returning false
		// without invoking the setter or mutating state.
		out.push(String(Reflect.defineProperty(ds, 'gen', {})));
		out.push(String(Reflect.defineProperty(ds, 'gen2', { configurable: true })));
		out.push(String(Reflect.defineProperty(ds, 'x', {})));
		out.push(String(el.hasAttribute('data-gen')));
		out.push(el.getAttribute('data-x'));

		// Data descriptor sets the data-* attribute.
		out.push(String(Reflect.defineProperty(ds, 'foo', { value: 'bar', configurable: true, enumerable: true, writable: true })));
		out.push(el.getAttribute('data-foo'));

		// WebIDL §3.9.3: writable/enumerable/configurable are ignored for data
		// descriptors on setter-backed legacy platform objects.
		out.push(String(Reflect.defineProperty(ds, 'nc', { value: '1', configurable: false, enumerable: false, writable: false })));
		var d = Object.getOwnPropertyDescriptor(ds, 'nc');
		out.push([d.value, d.writable, d.enumerable, d.configurable].join(','));

		// Data descriptor without [[Value]] (IsDataDescriptor is true because
		// [[Writable]] is present) invokes the setter with undefined.
		out.push(String(Reflect.defineProperty(ds, 'x', { writable: true })));
		out.push(el.getAttribute('data-x'));

		// Numeric keys on named-only DOMStringMap map to data-<n>.
		out.push(String(Reflect.defineProperty(ds, '0', { value: 'zero' })));
		out.push(ds['0']);
		delete ds['0'];
		out.push(String(el.hasAttribute('data-0')));

		// Legacy platform object cannot be made non-extensible.
		out.push(String(Reflect.preventExtensions(ds)));

		// Symbol keys remain ordinary properties.
		var sym = Symbol('s');
		Object.defineProperty(ds, sym, { get: function(){ return 42; }, configurable: true });
		out.push(String(ds[sym]));
		return out.join('|');
	})()`, "TypeError|x|false|false|x|false|false|false|false|false|1|true|bar|true|1,true,true,true|true|undefined|true|zero|false|false|42")
}

func TestListHooksDefineOwnProperty(t *testing.T) {
	e := webapitest.New(t, `<!doctype html><body>
		<select id="sel"></select>
		<span id="sp" class="foo"></span>
		<datalist id="dl"><option id="foo"></option></datalist>
		<video id="vid"></video>
	</body>`, webapitest.Options{})
	defer e.W.Close()

	// HTMLSelectElement: indexed property setter (WPT DefineOwnProperty.html).
	e.Expect(`(function(){
		var sel = document.getElementById('sel');
		var opt0 = document.createElement('option');
		var out = [];
		// Accessor and generic descriptors on unsupported index fail.
		out.push(String(Reflect.defineProperty(sel, '0', { get: function(){} })));
		out.push(String(Reflect.defineProperty(sel, '0', { set: function(){} })));
		out.push(String(Reflect.defineProperty(sel, '0', {})));
		out.push(String(Reflect.defineProperty(sel, '0', { configurable: true })));
		out.push(String(sel.length));

		// Data descriptor ignores writable/enumerable/configurable and yields
		// {writable: true, enumerable: true, configurable: true}.
		Object.defineProperty(sel, '0', { value: opt0, writable: false, enumerable: false, configurable: false });
		var d = Object.getOwnPropertyDescriptor(sel, '0');
		out.push([d.value === opt0, d.writable, d.enumerable, d.configurable].join(','));

		// Generic and accessor descriptors on supported index fail without deleting option 0.
		out.push(String(Reflect.defineProperty(sel, '0', {})));
		out.push(String(Reflect.defineProperty(sel, '0', { configurable: true })));
		out.push(String(Reflect.defineProperty(sel, '0', { get: function(){} })));
		out.push(String(sel.length));

		// Data descriptor with writable only passes undefined (removes option 0).
		out.push(String(Reflect.defineProperty(sel, '0', { writable: true })));
		out.push(String(sel.length));
		return out.join('|');
	})()`, "false|false|false|false|0|true,true,true,true|false|false|false|1|true|0")

	// DOMTokenList (read-only indexed), HTMLCollection (read-only named),
	// and AudioTrackList/VideoTrackList (empty indexed stubs without Item/Named).
	e.Expect(`(function(){
		var cl = document.getElementById('sp').classList;
		var hc = document.getElementById('dl').options;
		var vid = document.getElementById('vid');
		var out = [];
		out.push(String(Reflect.defineProperty(cl, '0', { value: 'bar', writable: true })));
		out.push(String(Reflect.defineProperty(cl, '1', { value: 'bar', writable: true })));
		out.push(String(Reflect.defineProperty(cl, '0', { get: function(){} })));
		out.push(cl[0]);

		out.push(String(Reflect.defineProperty(hc, 'foo', { value: true, writable: true })));
		out.push(String(Reflect.defineProperty(hc, 'foo', { get: function(){} })));
		out.push(String(Reflect.defineProperty(hc, 'expando', { value: 7, writable: true })));
		out.push(String(hc.expando));

		out.push(String(Reflect.defineProperty(vid.audioTracks, '0', { value: 1 })));
		out.push(String(vid.audioTracks[0]));
		out.push(String(Reflect.defineProperty(vid.videoTracks, '0', { value: 1 })));
		out.push(String(vid.videoTracks[0]));
		return out.join('|');
	})()`, "false|false|false|foo|false|false|true|7|false|undefined|false|undefined")
}

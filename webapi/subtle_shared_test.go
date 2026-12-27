package webapi_test

import "testing"

func TestSubtleRejectsSharedViews(t *testing.T) {
	e := newCryptoEnv(t, "https://example.test/")
	asyncCheck(t, e, `
 const buf=new WebAssembly.Memory({shared:true,initial:1,maximum:1}).buffer;
 const view=new Uint8Array(buf,0,12);
 const key=await S.generateKey({name:"AES-GCM",length:128},false,["encrypt"]);
 return [await en(S.digest("SHA-256",view)),
         await en(S.digest("SHA-256",new DataView(buf))),
         await en(S.encrypt({name:"AES-GCM",iv:view},key,new Uint8Array(1)))].join();
 `, "TypeError,TypeError,TypeError")
}

func TestSubtleSharedExponent(t *testing.T) {
	e := newCryptoEnv(t, "https://example.test/")
	asyncCheck(t, e, `
 const buf=new WebAssembly.Memory({shared:true,initial:1,maximum:1}).buffer;
 const exp=new Uint8Array(buf,0,3);
 exp.set([1,0,1]);
 return [await en(S.digest("SHA-256",buf)),
         await en(S.generateKey({name:"RSA-OAEP",modulusLength:2048,
                     publicExponent:exp,hash:"SHA-256"},false,["encrypt"]))].join();
 `, "TypeError,TypeError")
}

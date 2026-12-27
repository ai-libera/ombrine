package js

import "testing"

func TestRegisterBackedge(t *testing.T) {
	runProtectorJS(t, New(), `
 function check(x,y){if(!Object.is(x,y))throw Error(String(x)+" != "+String(y))}
 function both(n) {
  let k=0;
  for(let i=0;i<n;i++,k++) {
    if(i===2) continue;
    if(i>10) throw Error("termination");
  }
  return k;
 }
 function count(n) {
  let k=0;
  for(let i=1;i<=n;i++)k++;
  return k
 }
 function fixed() {
  let total=0;
  for(let i=0;i<8;i++)total+=i;
  return total
 }
 function change(a){
  let n=10,k=0;
  for(let i=0;i<n;i++) {
   k++;
   if(i===1)n=a
  }
  return k
 }
 function pair(x) {
  let y=0;
  x++;
  x++;
  y++;
  return x
 }
 check(both(5),5); check(both(0),0);
 check(both(2.5),3);check(both(NaN),0);
 check(count(3),3);check(count(-1),0);check(fixed(),28);
 check(change(4),4); check(change(NaN),2);
 let reads=0;
 check(change({valueOf(){reads++;return 5}}),5);check(reads,4);
 check(pair(1n),3n);check(pair(4),6);check(pair("1"),3);
 check(pair(2**53),2**53);
 function nested(n) {
  let k=0;
  for(let i=0;i<n;i++) for(let j=n;j>i;j--)k++;
  return k
 }
 check(nested(7),28)
 `)
}

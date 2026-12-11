import {test} from "node:test";
import assert from "node:assert/strict";
import {reviewValues} from "./changeReviews.ts";

test("values reviews preserve arbitrary nested fields, arrays and literal dotted keys",()=>{
 const before={image:{tag:"v1"},obsolete:"remove",args:["old"],nullable:"old"};
 const after={image:{tag:"v2"},args:["a","b"],nullable:null,annotations:{"example.com/key":"value"},empty:{},enabled:false};
 const values=reviewValues(before,after);
 assert.deepEqual(values,after);
 assert.equal("obsolete" in values,false);
 values.args.push("c");
 assert.deepEqual(after.args,["a","b"]);
});
test("removing every override and replacing map/scalar types are supported",()=>{
 assert.deepEqual(reviewValues({a:1},{}),{});
 assert.deepEqual(reviewValues({a:{b:1}},{a:[],x:null}),{a:[],x:null});
 assert.throws(()=>reviewValues({a:null},{a:null}),/no changed values/);
});

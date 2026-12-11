import {test} from "node:test";
import assert from "node:assert/strict";
import {reviewPatch} from "./changeReviews.ts";

test("review proposal sends only changed tuning leaves and preserves unrelated values",()=>{
 const before={replicaCount:1,image:{tag:"v1"},resources:{requests:{cpu:"100m",memory:"64Mi"},limits:{cpu:"1"}}};
 const after={...before,replicaCount:3,resources:{requests:{cpu:"200m",memory:"64Mi"},limits:{cpu:"1"}}};
 assert.deepEqual(reviewPatch(before,after),{replicaCount:3,resources:{requests:{cpu:"200m"}}});
 assert.equal(before.replicaCount,1);
 assert.deepEqual(reviewPatch({}, {resources:{limits:{cpu:"1",memory:"128Mi"}}}),{resources:{limits:{cpu:"1",memory:"128Mi"}}});
});
test("unsupported edits and override deletions reject the whole draft",()=>{
 for(const [before,after] of [
  [{replicaCount:1},{replicaCount:3,image:{tag:"new"}}],
  [{replicaCount:1},{}],
  [{resources:{requests:{cpu:"100m",memory:"64Mi"}}},{resources:{requests:{cpu:"200m"}}}],
  [{},{replicaCount:1.5}],
  [{},{resources:{limits:{cpu:1}}}],
  [{},{"resources.requests.cpu":"100m"}],
 ]) assert.throws(()=>reviewPatch(before,after));
});

import assert from 'node:assert/strict';
import {workspaceURL,parseWorkspaceURL} from '../../internal/adminhttp/ui/workspace-model.js';
import {createReadCache} from '../../internal/adminhttp/ui/read-cache.js';
const url=workspaceURL({page:'cabinet',pr:'pr-independent'});assert.equal(parseWorkspaceURL(url).pr,'pr-independent');assert.equal(parseWorkspaceURL(url).page,'cabinet');
let resolveOld,calls=0;
const cache=createReadCache(()=>{calls++;if(calls===1)return new Promise(resolve=>resolveOld=resolve);return Promise.resolve({graph:'new account'})});
const old=cache('/admin/versions/private');await Promise.resolve();cache.clear();const fresh=await cache('/admin/versions/private');assert.equal(fresh.graph,'new account');resolveOld({graph:'old account'});await old;assert.equal((await cache('/admin/versions/private')).graph,'new account');assert.equal(calls,2,'late private response must not refill a cleared account cache');
cache.clear();assert.equal((await cache('/admin/versions/private')).graph,'new account');assert.equal(calls,3);
console.log('PASS cabinet links and cache isolation across account changes with a late response');

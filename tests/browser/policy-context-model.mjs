import assert from 'node:assert/strict';
import {attributeChoices,conditionAttributeChoice,accessChoices,conditionIssues} from '../../internal/adminhttp/ui/policy-context.js';
const graph={categories:[{id:'a',name:'A',attributes:[{id:'risk',name:'Risk',kind:'integer'}],access_types:[{id:'read',name:'Read'}]},{id:'b',name:'B',attributes:[{id:'risk',name:'Risk',kind:'boolean'}],access_types:[{id:'pay',name:'Pay'}]}],resources:[{id:'r',category_id:'a',disabled_access_type_ids:['read']}]};
assert.equal(attributeChoices(graph,{}).length,2);
assert.equal(new Set(attributeChoices(graph,{}).map(a=>a.id)).size,2);
assert.equal(conditionAttributeChoice(graph,{}, {attribute:'risk',value:false}).categoryID,'b');
assert.equal(attributeChoices(graph,{conditions:[{kind:'resource_eq',value:'r'}]})[0].kind,'integer');
assert.deepEqual(accessChoices(graph,{conditions:[{kind:'resource_eq',value:'r'}]}),[]);
console.log('PASS category/type attribute identity and scoped resource accesses');

const changed={conditions:[{kind:'category_eq',value:'b'},{kind:'access_eq',value:'read'},{kind:'resource_attr_eq',attribute:'risk',value:10}]};
assert.match(conditionIssues(graph,changed)['condition:1'],/недоступен/);
assert.match(conditionIssues(graph,changed)['condition:2'],/тип значения/);
assert.equal(changed.conditions[1].value,'read','a context conflict preserves the old value');
console.log('PASS changed scope preserves values and identifies incompatible access/attribute');

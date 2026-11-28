import assert from 'node:assert/strict';
import {workspaceURL,parseWorkspaceURL,optionLabel,matchesRecord,possibleParents,usingSystems,hasCompleteOrder,setUsingOrder,moveUsingSystem,graphIssues} from '../../internal/adminhttp/ui/workspace-model.js';

const graph={categories:[{id:'cat',name:'Категория'}],resources:[{id:'root',name:'ИТ',category_id:'cat'},{id:'db',name:'База',category_id:'cat',parent_id:'root'},{id:'instance',name:'Экземпляр',category_id:'cat',parent_id:'db'},{id:'other',name:'База',category_id:'cat'}],people:[{id:'one',name:'Анна'},{id:'two',name:'Анна'}],uses:[{id:'a',consumer_id:'root',provider_id:'db',order:0},{id:'b',consumer_id:'other',provider_id:'db',order:0}]};
graph.resources[1].attributes={criticality:'high'};
const original=structuredClone(graph);
const omittedOrder=structuredClone(graph);delete omittedOrder.uses[0].order;
assert.equal(graphIssues(omittedOrder).length,0,'server omits zero use order; an unfinished sequence must remain saveable');
assert.equal(graphIssues(graph).length,0,'resource attribute values are not category definitions');
assert.equal(optionLabel(graph,'resources',graph.resources[1]),'ИТ → База');
assert.equal(optionLabel(graph,'people',graph.people[0]),'Анна · one');
assert.ok(matchesRecord(graph,'resources',graph.resources[2],'ит → база'));
assert.ok(matchesRecord(graph,'resources',graph.resources[2],'INSTANCE'));
assert.deepEqual(possibleParents(graph,'db').map(resource=>resource.id),['root','other']);
const uses=usingSystems(graph,'db');assert.equal(hasCompleteOrder(uses),false);assert.deepEqual(graph,original,'rendering order never mutates configuration');
setUsingOrder(uses);assert.equal(hasCompleteOrder(uses),true);assert.ok(moveUsingSystem(graph,'db','b',-1));assert.deepEqual(usingSystems(graph,'db').map(use=>use.consumer_id),['other','root']);
assert.equal(moveUsingSystem(graph,'db','b',-1),false);
graph.resources.push({id:'same',name:'База',category_id:'cat'});assert.equal(optionLabel(graph,'resources',graph.resources[3]),'База · other');
const route={page:'resources',entity:'ID / + ? &',draft:'draft + &'};assert.deepEqual(parseWorkspaceURL(workspaceURL(route)),{...route,version:'',prepared:'',preview:'',impact:''});
assert.equal(parseWorkspaceURL('#/catalog/not-a-page'),null);assert.equal(parseWorkspaceURL('#/%zz'),null);
assert.equal(parseWorkspaceURL('#/catalog').page,'resources');
graph.assignments=[{id:'new',resource_id:'db',role_id:'',subject_kind:'person',subject_id:''}];assert.ok(graphIssues(graph).some(issue=>issue.id==='new'));
graph.resources[1].parent_id='instance';assert.ok(graphIssues(graph).some(issue=>issue.field==='parent_id'));
console.log('PASS workspace paths/search/typed route encoding, parent restrictions, explicit ordering and local validation');

const numeric={categories:[{id:'numbers',name:'Числа',attributes:[{id:'amount',name:'Сумма',kind:'integer'}]}],resources:[{id:'r',name:'Ресурс',category_id:'numbers',attributes:{amount:Number.MAX_SAFE_INTEGER}}],policies:[{id:'p',name:'Политика',conditions:[{kind:'category_eq',value:'numbers'},{kind:'resource_attr_eq',attribute:'amount',value:-Number.MAX_SAFE_INTEGER}]}]};
assert.equal(graphIssues(numeric).length,0);
numeric.resources[0].attributes.amount=Number.MAX_SAFE_INTEGER+1;
numeric.policies[0].conditions[1].value=-Number.MAX_SAFE_INTEGER-1;
assert.ok(graphIssues(numeric).some(issue=>issue.id==='r'&&issue.message.includes('9 007')));
assert.ok(graphIssues(numeric).some(issue=>issue.id==='p'&&issue.message.includes('9 007')));
console.log('PASS safe integer boundaries for attributes and policy conditions');

assert.equal(parseWorkspaceURL(workspaceURL({page:'review',prepared:'v',impact:'opaque / id'})).impact,'opaque / id');

const scoped=workspaceURL({page:'policies',draft:'d',contextResource:'r / &'});
assert.equal(parseWorkspaceURL(scoped).contextResource,'r / &');
console.log('PASS policy workspace context survives its address');

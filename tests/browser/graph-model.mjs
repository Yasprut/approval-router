import assert from 'node:assert/strict';
import {graphModel,autoLayout,graphView,descendants,resourcePath,fittedCamera,zoomCamera,edgeGeometry,NODE_WIDTH,NODE_HEIGHT,validateRelation} from '../../internal/adminhttp/ui/graph-model.js';

const graph={resources:[
  {id:'root',name:'ИТ'}, {id:'platform',name:'PostgreSQL',parent_id:'root'},
  {id:'leaf',name:'PostgreSQL 143',parent_id:'platform'},
  {id:'external',name:'Финансы'}, {id:'external-child',name:'Скрытый потомок финансов',parent_id:'external'}
],people:[{id:'leaf',name:'Одноимённый UID человека'},{id:'deputy',name:'Заместитель'}],groups:[{id:'team',name:'Команда'}],roles:[{id:'owner',name:'Владелец'}],
assignments:[{id:'a',resource_id:'leaf',subject_kind:'group',subject_id:'team',role_id:'owner'}],memberships:[{id:'m',group_id:'team',person_id:'leaf'}],
uses:[{id:'u',consumer_id:'external',provider_id:'leaf',order:1}],replacements:[{id:'r',person_id:'leaf',replacement_person_id:'deputy',kind:'delegate'}]};
const original=JSON.stringify(graph),model=graphModel(graph),positions=autoLayout(model);
assert.notDeepEqual(positions['resource:leaf'],positions['person:leaf']);
assert.equal(model.byKey.size,8);
assert.ok(positions['resource:root'].x<positions['resource:platform'].x);
assert.ok(positions['resource:platform'].x<positions['resource:leaf'].x);
for(const [index,a] of model.nodes.entries())for(const b of model.nodes.slice(index+1)) {
  const p=positions[a.key],q=positions[b.key];
  assert.ok(p.x+NODE_WIDTH<=q.x||q.x+NODE_WIDTH<=p.x||p.y+NODE_HEIGHT<=q.y||q.y+NODE_HEIGHT<=p.y,`${a.key} overlaps ${b.key}`);
}
const shuffled=structuredClone(graph);
for(const value of Object.values(shuffled))if(Array.isArray(value))value.reverse();
shuffled.resources.find(resource=>resource.id==='leaf').name='Переименован';
assert.deepEqual(autoLayout(graphModel(shuffled)),positions,'order/rename must not alter coordinates');
assert.deepEqual([...descendants(graph,'platform')],['platform','leaf']);
assert.equal(resourcePath(graph,'leaf'),'ИТ → PostgreSQL → PostgreSQL 143');
const branch=graphView(model,'leaf',true,{memberships:true,replacements:true});
assert.ok(branch.boundary.has('resource:external'));
assert.ok(branch.boundary.has('resource:platform'));
assert.ok(branch.nodes.some(node=>node.key==='person:leaf'));
assert.ok(!branch.nodes.some(node=>node.key==='resource:external-child'),'external hierarchy must not expand');
assert.ok(!branch.nodes.some(node=>node.key==='resource:root'),'boundary context is one hop');
const hidden=graphView(model,'leaf',false,{});
assert.ok(hidden.boundaryCount>0);
assert.ok(!hidden.nodes.some(node=>node.key==='resource:external'));
assert.ok(graphView(model,'leaf',true,{uses:false}).edges.every(edge=>edge.type!=='uses'));
const camera=fittedCamera({x:-400,y:-200,width:2400,height:1600},800,600),anchor={x:125,y:234};
assert.ok(camera.scale<1);
const zoomed=zoomCamera(camera,0.8,anchor);
assert.ok(Math.abs((anchor.x-camera.x)/camera.scale-(anchor.x-zoomed.x)/zoomed.scale)<1e-8);
for(const [index,edge]of model.edges.entries()) {
  const geometry=edgeGeometry(edge,positions,index);
  assert.ok(!/NaN|Infinity/.test(geometry.path));
  const numbers=geometry.path.match(/-?\d+(?:\.\d+)?/g).map(Number);
  const end={x:numbers.at(-2),y:numbers.at(-1)},target=positions[edge.to];
  assert.ok(end.x<target.x||end.x>target.x+NODE_WIDTH||end.y<target.y||end.y>target.y+NODE_HEIGHT,'arrow tip must remain outside the card');
}
assert.match(validateRelation(graph,'parent',{resource_id:'root',parent_id:'leaf'}),/цикл/);
assert.match(validateRelation(graph,'uses',{consumer_id:'leaf',provider_id:'leaf',order:0}),/сам себя/);
assert.match(validateRelation(graph,'uses',{consumer_id:'external',provider_id:'leaf',order:2}),/уже существует/);
assert.equal(validateRelation(graph,'uses',{consumer_id:'external',provider_id:'leaf',order:2},'u'),'');
assert.equal(JSON.stringify(graph),original,'presentation must not mutate the catalog');
console.log('Graph model passed: hierarchy, stable geometry, typed UID, one-hop boundary, camera, relationship guards, immutable catalog');

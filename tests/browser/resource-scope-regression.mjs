import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import {chromium} from 'playwright';
if(process.env.SMOKE_ISOLATED!=='1')throw Error('Fresh isolated project required');
const base=process.env.UI_BASE_URL||'http://router:8081',browser=await chromium.launch({headless:true}),page=await browser.newPage({viewport:{width:1440,height:1000}}),errors=[],requests=[];
page.on('dialog',d=>d.accept());page.on('pageerror',e=>errors.push(e.message));page.on('request',r=>{if(r.url().includes('/admin/'))requests.push(r.method()+' '+r.url());});
const api=async(path,method='GET',data)=>{const r=await page.request.fetch(base+path,{method,data});assert.ok(r.ok(),await r.text());return r.json();};
const button=name=>page.getByRole('button',{name,exact:true}),select=name=>page.getByRole('combobox',{name,exact:true});
const save=()=>Promise.all([page.waitForResponse(r=>r.request().method()==='PUT'&&r.url()===base+'/admin/drafts/'+id),button('Сохранить черновик').click()]);
const id='scope-'+Date.now(),policyID='scoped-db',root='databases';
const request=resource_id=>({requester_id:'requester',resource_id,access_type_id:'db_read'});
const scoped=route=>route.diagnostics.matched_policy_ids.includes(policyID);
try{
 const graph=JSON.parse(await fs.readFile('/src/examples/enterprise/catalog.json','utf8'));
 const policy=structuredClone(graph.policies.find(p=>p.id==='db_read'));policy.id=policyID;policy.name='Область БД';policy.tasks[0].id='scoped-db-owner';graph.policies.push(policy);
 await api('/admin/drafts','POST',{id,graph});
 await page.goto(base+'/#/rules/policies/'+policyID+'?draft='+id);await select('Режим области').waitFor();await page.waitForLoadState('networkidle');
 const unrelated=()=>requests.filter(r=>!r.endsWith('/admin/approver-roles')).length;const before=unrelated();
 await select('Режим области').selectOption('subtree');await select('Общий корень').selectOption(root);
 const box=page.locator('.resource-scope');assert.equal(await box.getByRole('checkbox',{name:'Также применять к самому корню',exact:true}).isChecked(),false);
 const label=resourceID=>{let r=graph.resources.find(x=>x.id===resourceID),parts=[];while(r){parts.unshift(r.name);r=graph.resources.find(x=>x.id===r.parent_id);}return parts.join(' → ');};
 const redisPath=label('redis'),pgPath=label('pg-platform');
 await box.getByRole('checkbox',{name:'Исключить ресурс: '+redisPath,exact:true}).check();await box.getByRole('checkbox',{name:'Исключить ветвь: '+pgPath,exact:true}).check();
 assert(!await box.getByText('Склад',{exact:true}).count());
 // Mode conversion freezes current members, then selection can span siblings.
 await select('Режим области').selectOption('selected');await button('Снять выбор потомков').click();
 await box.getByRole('checkbox',{name:'Выбрать: '+label('pg-orders-prod'),exact:true}).check();await box.getByRole('checkbox',{name:'Выбрать: '+label('redis-sessions'),exact:true}).check();
 await page.waitForLoadState('networkidle');const beforeSearch=requests.length;
 await box.getByRole('searchbox',{name:'Поиск в области',exact:true}).fill('Redis');assert.equal(await box.getByRole('checkbox',{name:'Выбрать: '+label('pg-orders-prod'),exact:true}).count(),0);
 await box.getByRole('searchbox',{name:'Поиск в области',exact:true}).fill('');await page.waitForLoadState('networkidle');assert.equal(unrelated(),before,'scope editing must only refresh assignment research');assert.equal(requests.length,beforeSearch,'scope search must not make HTTP calls');
 // Fixing the common root preserves incompatible selections for correction.
 await select('Общий корень').selectOption('redis');await box.locator('.field-error').filter({hasText:'вне общего корня'}).waitFor();await select('Общий корень').selectOption(root);
 await button('Выбрать всех потомков').click();await button('Снять выбор потомков').click();await box.getByRole('checkbox',{name:'Выбрать: '+label('pg-orders-prod'),exact:true}).check();await box.getByRole('checkbox',{name:'Выбрать: '+label('redis-sessions'),exact:true}).check();
 await save();await page.waitForLoadState('networkidle');
 let saved=await api('/admin/drafts/'+id);assert.equal(saved.graph.policy_semantics_version,3);const scope=saved.graph.policies.find(p=>p.id===policyID).resource_scope;assert.deepEqual(new Set(scope.selected_resource_ids),new Set(['pg-orders-prod','redis-sessions']));assert.equal(scope.include_root,false);
 const selectedVersion=id+'-selected';await api('/admin/prepare','POST',{version_id:selectedVersion,draft_id:id,expected_revision:saved.revision});
 const preview=await api('/admin/previews','POST',{candidate_version_id:selectedVersion});assert.equal(preview.passed,true);assert.equal(preview.cases.length,22);
 const route=await api('/admin/versions/'+selectedVersion+'/calculate','POST',request('redis-sessions'));assert(scoped(route));assert(route.result.Ready?.length&&!route.result.Reasons?.length);
 await page.reload();await select('Режим области').waitFor();assert.equal(await select('Режим области').inputValue(),'selected');
 await select('Режим области').selectOption('subtree');await box.getByRole('checkbox',{name:'Исключить ветвь: '+pgPath,exact:true}).check();await save();
 saved=await api('/admin/drafts/'+id);const subtreeVersion=id+'-subtree';await api('/admin/prepare','POST',{version_id:subtreeVersion,draft_id:id,expected_revision:saved.revision});
 assert(scoped(await api('/admin/versions/'+subtreeVersion+'/calculate','POST',request('redis-sessions'))));const excluded=await api('/admin/versions/'+subtreeVersion+'/calculate','POST',request('pg-orders-prod'));assert(!scoped(excluded));assert.equal(excluded.diagnostics.policy_checks.find(p=>p.policy_id===policyID).scope_reason,'branch_excluded');assert(excluded.diagnostics.matched_policy_ids.includes('db_read'),'other policies remain active');
 await page.getByText('Совместная схема и потенциальный охват',{exact:true}).click();await button('Показать потенциальный охват').click();await page.locator('.policy-scope').getByText('Потенциально:',{exact:false}).waitFor();await page.locator('.policy-scope').getByText('Ресурсы области и результат исследования',{exact:true}).click();await page.locator('.policy-scope').getByText('Ресурс находится в исключённой ветви',{exact:false}).first().waitFor();
 const baselinePreview=await api('/admin/previews','POST',{candidate_version_id:subtreeVersion});assert.equal(baselinePreview.passed,true);await api('/admin/publish','POST',{review_id:baselinePreview.id,approved_result_sha256:baselinePreview.result_sha256});
 // A moved descendant changes the new snapshot, leaving prepared views pinned.
 const changed=structuredClone(saved.graph);changed.resources.find(r=>r.id==='pg-orders-prod').parent_id='redis';
 const update=await api('/admin/drafts/'+id,'PUT',{graph:changed,expected_revision:saved.revision});const movedVersion=id+'-moved';await api('/admin/prepare','POST',{version_id:movedVersion,draft_id:id,expected_revision:update.revision});
 assert(scoped(await api('/admin/versions/'+movedVersion+'/calculate','POST',request('pg-orders-prod'))));assert(!scoped(await api('/admin/versions/'+subtreeVersion+'/calculate','POST',request('pg-orders-prod'))));
 const finalPreview=await api('/admin/previews','POST',{candidate_version_id:movedVersion});assert.equal(finalPreview.passed,true);
 const impact=await api('/admin/impacts','POST',{candidate_version_id:movedVersion,requester_id:'requester',focus_resource_ids:['pg-orders-prod'],max_scenarios:32});assert(impact.id);assert(impact.rows.some(row=>row.difference.changes?.some(change=>change.kind==='added')),'impact must show the moved resource gaining approval');
 await api('/admin/publish','POST',{review_id:finalPreview.id,approved_result_sha256:finalPreview.result_sha256});assert.equal((await api('/admin/active')).active.version_id,movedVersion);
 // Mobile and saved state still offer an operable scope editor.
 await page.setViewportSize({width:390,height:844});await page.goto(base+'/#/rules/policies/'+policyID+'?draft='+id);await select('Общий корень').waitFor();assert.equal(await select('Общий корень').inputValue(),root);await select('Режим области').selectOption('selected');await button('Снять выбор потомков').click();await button('Выбрать всех потомков').click();
 assert.deepEqual(errors,[]);console.log('PASS common root, optional root, node/branch exclusions, sibling selection, bulk descendants, preserved conflicts, saved scope, zero HTTP on editing, Rego coverage/diagnostics, 22 legacy checks, pinned moves, impact, publication and 390px');
}catch(error){console.error('UI errors',errors);console.error((await page.locator('body').innerText()).slice(-6000));throw error;}finally{await browser.close();}

import assert from 'node:assert/strict';
import {chromium} from 'playwright';
import {navigate} from './navigation.mjs';

if(process.env.SMOKE_ISOLATED!=='1')throw new Error('Use a fresh isolated Compose project');
const base=process.env.UI_BASE_URL||'http://router:8081';
const browser=await chromium.launch({headless:true});
const page=await browser.newPage({viewport:{width:1600,height:1000}});
const errors=[];page.on('pageerror',error=>errors.push(error.message));
const api=async(path,method='GET',data)=>{
  const response=await page.request.fetch(base+path,{method,data,timeout:120000});
  assert.ok(response.ok(),`${path}: ${response.status()} ${await response.text()}`);
  return response.json();
};
try {
  if(process.argv.includes('--verify-restart')){
    const saved=await api('/admin/drafts/enterprise-demo-v2');
    assert.equal(saved.revision,2);
    assert.equal(saved.graph.resources.find(resource=>resource.id==='org-atlas').name,'Atlas Commerce · правка оператора');
    console.log('PASS repeated import preserves the saved operator revision');
    process.exitCode=0;
  } else {
  assert.equal((await api('/admin/active')).active,null);
  const draft=await api('/admin/drafts/enterprise-demo-v2');
  assert.equal(draft.revision,1);
  assert.equal(draft.graph.resources.length,98);
  assert.equal(draft.graph.people.length,293);
  await page.goto(base+'/#/catalog/resources/org-atlas?draft=enterprise-demo-v2');
  await page.locator('[data-entity-id="org-atlas"]').waitFor();
  await page.goto(base+'/#/catalog/resources/ber1-forklift?draft=enterprise-demo-v2');
  await page.locator('[data-entity-id="ber1-forklift"]').waitFor();
  assert.match(await page.locator('.resource-breadcrumbs').innerText(),/Atlas Commerce.*Логистика.*Европа.*FC-BER1.*Оборудование/s);
  await navigate(page,'Граф связей');
  await page.getByRole('group',{name:'Граф ресурсов и связей',exact:true}).waitFor();
  assert.equal(await page.locator('[data-node-key]').count(),498);
  await page.getByRole('combobox',{name:'Выбрать объект',exact:true}).selectOption('resource:pg-orders-prod');
  await page.getByRole('button',{name:'Показать эту ветвь',exact:true}).click();
  assert.equal(await page.locator('[data-node-key="resource:order-service"]').getAttribute('data-boundary'),'true');
  assert.equal(await page.locator('[data-node-key="resource:checkout-service"]').getAttribute('data-boundary'),'true');
  assert.equal(await page.locator('[data-node-key="resource:site-ber1"]').count(),0);
  assert.deepEqual((await api('/admin/drafts/enterprise-demo-v2')).graph,draft.graph,'visual actions preserve the draft');
  console.log('PASS automatic draft seed, deep resource paths and focused graph');

  await api('/admin/prepare','POST',{version_id:'enterprise-test',draft_id:draft.id,expected_revision:1});
  const preview=await api('/admin/previews','POST',{candidate_version_id:'enterprise-test'});
  assert.equal(preview.cases.length,22);
  assert.equal(preview.passed,true,JSON.stringify(preview.cases.filter(item=>!item.passed)));
  const result=id=>preview.cases.find(item=>item.id===id).candidate;
  const stages=id=>result(id).Ready;
  assert.equal(stages('01-prod-read-pii').length,2);
  assert.equal(stages('02-prod-write-two-systems').length,4);
  assert.deepEqual(stages('02-prod-write-two-systems').slice(1,3).map(stage=>stage.Tasks[0].ApprovalResourceID),['order-service','checkout-service']);
  assert.equal(result('02-prod-write-two-systems').SelectedLayoutID,'db-production');
  const all=stages('03-prod-admin-all');
  assert.equal(all.length,4);
  assert.equal(all[0].Tasks[0].Mode,'all');
  assert.deepEqual(all[0].Tasks[0].CandidateUserIDs,['anna','boris']);
  assert.equal(all[0].Tasks[0].Evidence.find(item=>item.UserID==='boris').Paths.length,2);
  assert.equal(all[3].Tasks.length,2,'security and compliance tasks are parallel');
  assert.equal(stages('04-read-audit-exception').length,1);
  assert.equal(stages('05-long-db-access').length,3);
  assert.equal(stages('06-dev-write').length,1);
  assert.equal(stages('07-missing-criticality').length,1,'missing attributes never inherit a parent value');
  const finance=stages('11-finance-export-all');
  assert.equal(result('11-finance-export-all').SelectedLayoutID,'data-finance');
  assert.equal(finance.length,3);
  assert.deepEqual(finance[0].Tasks[0].CandidateUserIDs,['finance-a','finance-b']);
  assert.equal(finance[0].Tasks[0].Mode,'all');
  assert.equal(finance[2].Tasks.length,2);
  assert.equal(stages('16-warehouse-site-only').length,1,'requesting a site does not include children');
  assert.equal(stages('17-forklift-safety-all').length,2);
  assert.equal(stages('17-forklift-safety-all')[1].Tasks[0].Mode,'all');
  assert.deepEqual(stages('17-forklift-safety-all')[1].Tasks[0].CandidateUserIDs,['safety-eu','staff-ber1-safety-1']);
  assert.equal(stages('19-low-risk-scanner').length,1);
  for(const id of ['21-unassigned-no-inheritance','22-undefined-system-order']){
    assert.equal(result(id).Ready?.length||0,0,'unresolved never returns a partial route');
    assert.ok(result(id).Reasons.length);
  }
  assert.equal((await api('/admin/active')).active,null,'seed, preparation and previews never publish');
  console.log('PASS all 22 mandatory scenarios and exact task semantics');

  // Publication is limited to this fresh test project, to exercise real absence data.
  await api('/admin/publish','POST',{review_id:preview.id,approved_result_sha256:preview.result_sha256});
  const today=new Intl.DateTimeFormat('en-CA',{timeZone:'Europe/Moscow',year:'numeric',month:'2-digit',day:'2-digit'}).format(new Date());
  await api('/admin/absences/confirm','POST',{id:'enterprise-anna-leave',person_id:'anna',starts_on:today,ends_on:today});
  const request={requester_id:'requester',resource_id:'pg-orders-prod',access_type_id:'db_write'};
  const any=(await api('/admin/versions/enterprise-test/calculate','POST',request)).result;
  assert.deepEqual(any.Ready[0].Tasks[0].CandidateUserIDs,['boris']);
  const absentAll=(await api('/admin/versions/enterprise-test/calculate','POST',{...request,access_type_id:'db_admin'})).result;
  assert.equal(absentAll.Ready[0].Tasks.length,2);
  const substitute=absentAll.Ready[0].Tasks.find(task=>task.CandidateUserIDs.includes('db-x'));
  assert.equal(substitute.Mode,'any_one');assert.deepEqual(substitute.CandidateUserIDs,['db-x','db-y']);
  assert.deepEqual(absentAll.Ready[0].Tasks.find(task=>task!==substitute).CandidateUserIDs,['boris']);
  draft.graph.resources.find(resource=>resource.id==='org-atlas').name='Atlas Commerce · правка оператора';
  const edited=await api('/admin/drafts/enterprise-demo-v2','PUT',{expected_revision:1,graph:draft.graph});
  assert.equal(edited.revision,2);
  assert.deepEqual(errors,[]);
  console.log('PASS confirmed absence: ANY retains Boris; ALL requires Boris and one of two substitutes');
  }
} finally {await browser.close();}

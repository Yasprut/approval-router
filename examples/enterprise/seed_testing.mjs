// Run inside the existing browser-tools image on atlas-demo_default.
// Only the initial testing baseline is published; the nine proposals stay open.
import fs from 'node:fs';
import assert from 'node:assert/strict';
import {createRequire} from 'node:module';
const {request} = createRequire('/tests/browser/package.json')('playwright');
const root = process.env.FIXTURE_ROOT || '/fixtures';
const out = process.env.EVIDENCE_ROOT || '/evidence';
const base = process.env.ADMIN_URL || 'http://atlas-demo-router-1:8081';
const mode = process.argv[2];
const credentials = JSON.parse(fs.readFileSync(root+'/var/enterprise-testing/credentials.json'));
const graph = JSON.parse(fs.readFileSync(root+'/examples/enterprise/catalog-testing.json'));
const manifestFile = out+'/manifest.json';
const contexts = [];
let manifest = fs.existsSync(manifestFile) ? JSON.parse(fs.readFileSync(manifestFile)) : {proposals:[]};
const save = () => fs.writeFileSync(manifestFile, JSON.stringify(manifest,null,2)+'\n');
async function login(id) {
  const client = await request.newContext({baseURL:base,timeout:120000});
  contexts.push(client);
  const response = await client.post('/admin/session/login',{data:{id,password:credentials[id].password}});
  assert.equal(response.status(),200);
  const session = await response.json();
  return async (path,method='GET',data,status=200) => {
    const response = await client.fetch(path,{method,data,headers:{'X-CSRF-Token':session.csrf_token}});
    const body = await response.json();
    assert.equal(response.status(),status,`${method} ${path}: ${JSON.stringify(body)}`);
    return body;
  };
}
const condition=(kind,value,attribute)=>({kind,value,...(attribute?{attribute}:{})});
const task=(id,position,role,mode='any_one')=>({id,position,source:'target',role_id:role,mode,replacement_template_id:'deputies-first'});
const entity=(g,key,id)=>{const value=g[key].find(x=>x.id===id);assert.ok(value,`${key}/${id}`);return value};
async function baseline(admin) {
  const existing = await admin('/admin/active/graph');
  if (existing.active) {
    assert.equal(existing.active.version_id,manifest.baseline?.version_id,'Active already exists; do not replace user publications');
  } else {
    const drafts = await admin('/admin/drafts');
    const id='enterprise-testing-baseline';
    let draft;
    if (drafts.drafts.some(d=>d.id===id)) draft=await admin('/admin/drafts/'+id);
    else draft=await admin('/admin/drafts','POST',{id,graph,base_version_id:''},201);
    assert.deepEqual(draft.graph,graph);
    const queue=await admin('/admin/pull-requests');
    let pr=queue.pull_requests.find(p=>p.draft_id===id);
    if(!pr) pr=await admin('/admin/pull-requests','POST',{draft_id:id,expected_revision:draft.revision,title:'Учебная основа enterprise-demo-v2: общие требования и кабинет',description:'Начальная учебная конфигурация Atlas. Исходная ревизия 7 и база PostgreSQL сохранены в резервной копии. Эксперименты Redis сохранены с целью user-redis; восстановлено базовое чтение БД. Общие требования включены явно, добавлены четыре учебных ресурса и явные назначения. 22 прежние проверки сохранены, добавлены 6 точных/неготовых проверок. Этот PR создаёт начальную активную версию; остальные девять предложений останутся на рассмотрении.'},201);
    let details=await admin('/admin/pull-requests/'+pr.id);
    if(!details.preview) {
      await admin('/admin/pull-requests/'+pr.id+'/prepare','POST',{expected_revision:details.pull_request.revision},201);
      details=await admin('/admin/pull-requests/'+pr.id);
    }
    fs.writeFileSync(out+'/baseline-review.json',JSON.stringify(details,null,2));
    assert.equal(details.preview.cases.length,28);
    assert.equal(details.preview.passed,true,'Baseline must pass all mandatory expectations');
    const accepted=await admin('/admin/pull-requests/'+pr.id+'/accept','POST',{expected_revision:details.pull_request.revision,review_id:details.preview.id,approved_result_sha256:details.preview.result_sha256,acknowledge_common_changes:true});
    assert.equal(accepted.status,'published');
    manifest.baseline={pr_id:accepted.id,version_id:accepted.candidate_version_id,mandatory_cases:28};
    save();
  }
  const draft=await admin('/admin/drafts/enterprise-demo-v2');
  if(JSON.stringify(draft.graph)!==JSON.stringify(graph)) {
    const before=JSON.parse(fs.readFileSync(root+'/var/enterprise-testing/backup/draft-before.json'));
    assert.equal(draft.revision,before.revision,'Operator changed legacy draft; do not overwrite');
    assert.equal(draft.graph_sha256,before.graph_sha256);
    const updated=await admin('/admin/drafts/enterprise-demo-v2','PUT',{expected_revision:draft.revision,graph});
    manifest.legacy_draft_revision=updated.revision;
    save();
  }
  console.log('Published checked initial baseline and updated enterprise-demo-v2; all old drafts retained');
}
function definitions() {
  return [
    {number:1,author:'editor1',title:'[01] Новый Redis для рекомендаций',description:'Добавлен Redis Recommendations в ветке Redis: явные технический и бизнес-владельцы, ИБ и пустая локальная схема. Для db_read на 31 день ожидаются владелец → ИБ → бизнес-владелец. Проверить назначение людей и охват общих требований; независим от PR 02.',apply(g){
      g.resources.push({id:'demo-redis-recommendations',name:'Redis Recommendations · новый экземпляр',category_id:'database',parent_id:'redis',requestable:true,attributes:{dbms:'redis',environment:'development',criticality:'low',contains_pii:false}});
      for(const [role,subject] of [['technical_owner','anna'],['security_reviewer','security-mina'],['business_owner','app-olga']])g.assignments.push({id:'proposal-01-'+role,resource_id:'demo-redis-recommendations',role_id:role,subject_kind:'person',subject_id:subject});
      g.layouts.push({id:'demo-layout-recommendations',name:'Recommendations · без частных проверок',conditions:[condition('resource_eq','demo-redis-recommendations')],positions:[],replaces_layout_ids:['db-standard','db-production']});
    }},
    {number:2,author:'editor2',title:'[02] Локальное согласование обслуживания Redis',description:'Только для Учебного Redis с пустой схемой, цель maintenance. Добавлена собственная проверка технического владельца. На 31 день: общий владелец → локальная проверка → ИБ → бизнес-владелец. Общее правило не копируется из PostgreSQL. Этот PR независим от PR 01: примите их по очереди с обновлением основания.',apply(g){
      entity(g,'layouts','demo-layout-demo-redis-empty').positions.push({id:'demo-redis-maintenance',name:'Частная проверка обслуживания Redis',kind:'parallel'});
      g.policies.push({id:'demo-redis-maintenance',name:'Redis: частное обслуживание',conditions:[condition('resource_eq','demo-redis-empty'),condition('purpose_eq','maintenance')],tasks:[task('demo-redis-maintenance-task','demo-redis-maintenance','technical_owner')]});
    }},
    {number:3,author:'editor1',title:'[03] PostgreSQL Orders: частный контроль миграции',description:'Для pg-orders-prod с целью migration добавлена локальная проверка бизнес-владельца. Обязательные владельцы, использующие системы и ИБ сохраняются. Другие PostgreSQL и Redis не получают эту задачу. Проверить db_write + migration.',apply(g){
      entity(g,'layouts','db-production').positions.push({id:'demo-orders-migration',name:'Частное согласование миграции Orders',kind:'parallel'});
      g.policies.push({id:'demo-orders-migration',name:'Orders: частный контроль миграции',conditions:[condition('resource_eq','pg-orders-prod'),condition('purpose_eq','migration'),condition('access_eq','db_write')],tasks:[task('demo-orders-migration-task','demo-orders-migration','business_owner','all')]});
    }},
    {number:4,author:'editor2',title:'[04] Явное исключение ИБ для учебного Redis',description:'Узкое учебное исключение только demo-redis-empty, цель approved-maintenance. Причина указана. На 31 день остаются общий технический владелец и бизнес-владелец, снимается только demo-db-long-security-task. В остальных заявках ИБ сохраняется. Администратор должен отдельно подтвердить рассмотрение исключения.',apply(g){
      g.policies.push({id:'demo-redis-approved-exception',name:'Учебный Redis: согласованное исключение ИБ',conditions:[condition('resource_eq','demo-redis-empty'),condition('purpose_eq','approved-maintenance')],exclude_task_ids:['demo-db-long-security-task'],exception_reason:'Учебный пример: доступ для планового обслуживания заранее согласован ИБ. Исключение действует только для одного учебного Redis и цели approved-maintenance; ответственность владельцев сохраняется.'});
    }},
    {number:5,author:'editor1',title:'[05] Redis Sessions: включить контроль персональных данных',description:'Явный contains_pii меняется с false на true. Общая защищённая политика чтения ПДн начинает применяться к Redis Sessions без копирования PostgreSQL-схемы. Для db_read на 30 дней ожидаются технический владелец → защита данных. Рассмотреть предупреждение об изменении охвата.',apply(g){entity(g,'resources','redis-sessions').attributes.contains_pii=true}},
    {number:6,author:'editor2',title:'[06] Учебная ошибка: удалён владелец Redis — исправить до принятия',description:'Предлагается понятнее назвать учебный Redis, но намеренно удалено явное назначение technical_owner у demo-redis-empty. Ресурс родителя не служит запасным владельцем. Проверки 23/24 должны FAIL, результат заявки APPROVER_NOT_ASSIGNED, публикация блокируется. Вернуть назначение Анны Морозовой в редакторе PR, сохранив новое название, применить исправление к PR и подготовить заново. Не меняйте обязательные ожидания, чтобы принять этот PR.',apply(g){entity(g,'resources','demo-redis-empty').name='Учебный Redis · стенд обслуживания';g.assignments=g.assignments.filter(a=>a.resource_id!=='demo-redis-empty'||a.role_id!=='technical_owner')}},
    {number:7,author:'editor1',title:'[07] Название Redis: вариант команды платформы',description:'Session Cache · Redis 07 переименован в Redis Sessions · Platform. Конфликтует по одному полю name с PR 08. Сначала принять любой один, затем обновить основание другого: появится явный выбор текущего или предложенного названия. Никакие политики/назначения не меняются.',apply(g){entity(g,'resources','redis-sessions').name='Redis Sessions · Platform'}},
    {number:8,author:'editor2',title:'[08] Название Redis: вариант команды продукта',description:'Тот же ресурс переименован в Session Cache · Commerce. Конфликтует только по name с PR 07 после публикации одного из них. Это отдельный PR, а не объединённый пакет. Разрешить конфликт в карточке и подготовить заново.',apply(g){entity(g,'resources','redis-sessions').name='Session Cache · Commerce'}},
    {number:9,author:'admin',title:'[09] Общее требование: дополнительная ИБ при доступе к БД > 90 дней',description:'Администратор предлагает дополнительную защищённую задачу ИБ для всех БД в поддереве Базы данных при сроке больше 90 дней. На 90 дней маршрут прежний; на 91 в общем завершении две отдельные задачи ИБ параллельно. Для Redis с пустой локальной схемой требование тоже действует. Проверить покрытие ролей и отдельно подтвердить общее изменение; авторство admin не означает автоматическое принятие.',apply(g){
      g.policies.push({id:'demo-db-very-long-security',name:'Общее: дополнительный контроль БД дольше 90 дней',protected:true,resource_scope:{root_id:'databases',mode:'subtree',include_root:false},conditions:[condition('category_eq','database'),condition('duration_gt',90)],tasks:[task('demo-db-very-long-security-task','common-controls','security_reviewer','all')]});
    }},
  ];
}
async function proposals(admin) {
  const active=await admin('/admin/active/graph');
  assert.equal(active.active.version_id,manifest.baseline.version_id,'Do not reseed after user publications');
  const clients={admin,editor1:await login('editor1'),editor2:await login('editor2')};
  const stored=await admin('/admin/research-scenarios');
  const scenarios=JSON.parse(fs.readFileSync(root+'/examples/enterprise/scenarios-testing.json'));
  const missing=scenarios.filter(item=>!stored.scenarios.some(s=>s.id===item.id));
  if(missing.length)await admin('/admin/research-scenarios','PUT',{expected_revision:stored.revision,scenarios:[...stored.scenarios,...missing]});
  for(const item of definitions()) {
    if(manifest.proposals.some(p=>p.number===item.number))continue;
    const g=structuredClone(active.active.graph);item.apply(g);
    const api=clients[item.author],id='enterprise-testing-'+String(item.number).padStart(2,'0');
    const drafts=await api('/admin/drafts');
    const draft=drafts.drafts.some(d=>d.id===id)?await api('/admin/drafts/'+id):await api('/admin/drafts','POST',{id,base_version_id:active.active.version_id,graph:g},201);
    assert.deepEqual(draft.graph,g);
    const queue=await admin('/admin/pull-requests');
    let p=queue.pull_requests.find(p=>p.draft_id===id);
    if(!p)p=await api('/admin/pull-requests','POST',{draft_id:id,expected_revision:draft.revision,title:item.title,description:item.description},201);
    assert.equal(p.status,'open');
    manifest.proposals.push({number:item.number,id:p.id,draft_id:id,author:item.author,title:item.title,url:'http://127.0.0.1:18082/#/cabinet?pr='+p.id});save();
    console.log(item.title);
  }
  // Prepare one good proposal and the deliberately bad one, without publishing.
  for(const number of [1,6]) {
    const item=manifest.proposals.find(p=>p.number===number);
    let details=await admin('/admin/pull-requests/'+item.id);
    if(!details.preview) {
      await admin('/admin/pull-requests/'+item.id+'/prepare','POST',{expected_revision:details.pull_request.revision},201);
      details=await admin('/admin/pull-requests/'+item.id);
    }
    assert.equal(details.preview.passed,number===1);
    fs.writeFileSync(out+'/proposal-'+number+'-review.json',JSON.stringify(details,null,2));
    item.prepared=true;item.passed=details.preview.passed;save();
  }
  const detail=[];
  for(const item of manifest.proposals)detail.push(await admin('/admin/pull-requests/'+item.id));
  assert.equal(detail.length,9);assert.ok(detail.every(p=>p.pull_request.status==='open'&&!p.base_stale));
  fs.writeFileSync(out+'/pending-proposals.json',JSON.stringify(detail,null,2));
  console.log('Nine independent proposals are open; proposal 01 passes and proposal 06 correctly fails');
}
try {
  const admin=await login('admin');
  if(mode==='baseline')await baseline(admin);
  else if(mode==='proposals')await proposals(admin);
  else throw new Error('Expected baseline or proposals');
} finally { for(const context of contexts)await context.dispose(); }

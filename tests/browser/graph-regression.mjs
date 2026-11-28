import {navigate} from './navigation.mjs';
import assert from 'node:assert/strict';
import {chromium} from 'playwright';

if(process.env.SMOKE_ISOLATED!=='1')throw new Error('Use a fresh isolated Compose project');
const base=process.env.UI_BASE_URL||'http://router:8081';
const browser=await chromium.launch({headless:true}),page=await browser.newPage({viewport:{width:1600,height:1000}});
const errors=[];page.on('pageerror',error=>errors.push(error.message));page.on('dialog',dialog=>dialog.accept());
const click = async label => {if(!await navigate(page,label))await page.getByRole('button',{name:label,exact:true}).click();};
const api=async(path,method='GET',data)=>{
  const response=await page.request.fetch(base+path,{method,data});assert.ok(response.ok(),`${path}: ${response.status()} ${await response.text()}`);return response.json();
};
const node=key=>page.locator(`[data-node-key="${key}"]`);
const position=async key=>{
  const numbers=(await node(key).getAttribute('transform')).match(/-?\d+(?:\.\d+)?/g).map(Number);return{x:numbers[0],y:numbers[1]};
};
const camera=async()=>page.locator('.graph-surface svg').evaluate(svg=>({x:Number(svg.dataset.cameraX),y:Number(svg.dataset.cameraY),scale:Number(svg.dataset.scale)}));
const choose=key=>page.getByRole('combobox',{name:'Выбрать объект',exact:true}).selectOption(key);
const samePoint=(a,b)=>{assert.ok(Math.abs(a.x-b.x)<0.5,`${a.x} != ${b.x}`);assert.ok(Math.abs(a.y-b.y)<0.5,`${a.y} != ${b.y}`);};
const unchanged=async(before,draftID)=>assert.deepEqual((await api('/admin/drafts/'+draftID)).graph,before);
const notice=text=>page.locator('#notice').filter({hasText:text}).waitFor();
async function freePoint() {
  return page.locator('.graph-surface svg').evaluate(svg=>{
    const rect=svg.getBoundingClientRect();
    for(const dx of [10,rect.width-10,rect.width/2])for(const dy of [10,rect.height-10,rect.height/2]) {
      const x=rect.left+dx,y=rect.top+dy,target=document.elementFromPoint(x,y);
      if(svg.contains(target)&&!target.closest('[data-node-key],[data-edge-key]'))return{x,y};
    }
    throw new Error('No free pan area');
  });
}
try {
  await page.goto(base);assert.equal((await api('/admin/active')).active,null);
  const graph=await api('/demo.json');
  graph.resources.push(
    {id:'it-root',name:'ИТ',category_id:'database',requestable:false},
    {id:'databases',name:'Базы данных',category_id:'database',parent_id:'it-root',requestable:false},
    {id:'postgres-platform',name:'PostgreSQL',category_id:'database',parent_id:'databases',requestable:false},
    {id:'billing-two',name:'Вторая финансовая система',category_id:'database',requestable:false},
    {id:'billing-child',name:'Потомок внешней системы',category_id:'database',parent_id:'billing',requestable:false},
    {id:'anna',name:'Ресурс с UID человека',category_id:'equipment',requestable:false}
  );
  graph.resources.find(resource=>resource.id==='pg143').parent_id='postgres-platform';
  graph.uses.push({id:'u-two',consumer_id:'billing-two',provider_id:'pg143',order:2});
  graph.assignments.push({id:'a-two',resource_id:'billing-two',role_id:'system_owner',subject_kind:'person',subject_id:'billing-owner'});
  const draft=await api('/admin/drafts','POST',{id:'graph-fixture',graph});
  await api('/admin/prepare','POST',{version_id:'graph-version',draft_id:draft.id,expected_revision:1});
  const request={requester_id:'requester',resource_id:'pg143',access_type_id:'modify'};
  const baseline=(await api('/admin/versions/graph-version/calculate','POST',request)).result;
  assert.ok(baseline.Ready?.length);
  const preview=await api('/admin/previews','POST',{candidate_version_id:'graph-version'});assert.equal(preview.passed,true);
  await api('/admin/publish','POST',{review_id:preview.id,approved_result_sha256:preview.result_sha256});
  await page.reload();await click('Посмотреть опубликованный граф');
  await page.getByRole('group',{name:'Граф ресурсов и связей',exact:true}).waitFor();
  assert.equal(await page.getByRole('button',{name:'Добавить связь',exact:true}).isDisabled(),true);
  await choose('resource:pg143');await click('100%');await click('К выбранному');
  await node('resource:pg143').focus();await page.keyboard.press('ArrowRight');
  assert.deepEqual((await api('/admin/active/graph')).active.graph,graph);
  await click('Черновики');await page.locator('.subcard').getByRole('button',{name:'Открыть',exact:true}).click();
  await page.getByRole('heading',{name:'Ресурсы',level:1}).waitFor();await click('Граф связей');
  await page.getByRole('group',{name:'Граф ресурсов и связей',exact:true}).waitFor();
  assert.equal(await page.locator('[data-node-key]').count(),graph.resources.length+graph.people.length+graph.groups.length);
  assert.ok((await position('resource:it-root')).x<(await position('resource:pg143')).x);
  const initialCamera=await camera();assert.ok(initialCamera.scale<1);
  const initial=await position('resource:pg143');
  await page.locator('[data-tree-key="pg143"]').click();samePoint(await camera(),initialCamera);
  assert.equal((await camera()).scale,initialCamera.scale);
  assert.equal(await page.locator('[data-tree-key="pg143"]').getAttribute('aria-pressed'),'true');
  await click('Показать эту ветвь');
  assert.equal(await node('resource:pg143').getAttribute('data-boundary'),'false');
  assert.equal(await node('resource:billing').getAttribute('data-boundary'),'true');
  assert.equal(await node('resource:billing-two').getAttribute('data-boundary'),'true');
  assert.equal(await node('resource:billing-child').count(),0);
  assert.equal(await node('resource:it-root').count(),0);
  assert.equal(await node('person:anna').count(),1);assert.equal(await node('resource:anna').count(),0);
  await page.getByRole('checkbox',{name:'Внешние связи ветви',exact:true}).uncheck();
  assert.equal(await node('resource:billing').count(),0);
  assert.match(await page.locator('.graph-live').innerText(),/Внешних объектов:.*скрыты/);
  await page.getByRole('checkbox',{name:'Внешние связи ветви',exact:true}).check();
  await page.getByRole('button',{name:'Свернуть: ИТ',exact:true}).click();
  assert.equal(await page.locator('[data-tree-key="pg143"]').count(),0);assert.equal(await node('resource:pg143').count(),1);
  await page.getByRole('button',{name:'Развернуть: ИТ',exact:true}).click();
  await click('Весь каталог');assert.equal(await node('resource:billing-child').count(),1);
  const fullCamera=await camera();samePoint(fullCamera,initialCamera);assert.equal(fullCamera.scale,initialCamera.scale);
  await choose('person:anna');assert.match(await page.locator('.graph-inspector').innerText(),/Человек · UID: anna/);
  await choose('group:db-owners');assert.match(await page.locator('.graph-inspector').innerText(),/Группа · UID: db-owners/);
  await page.locator('.graph-inspector').getByRole('button',{name:/Назначение: Технический владелец/}).click();
  assert.equal(await page.locator('[data-edge-key="assignments:a1"]').getAttribute('aria-pressed'),'true');
  await page.getByRole('checkbox',{name:/^Членство/}).check();await page.getByRole('checkbox',{name:/^Замены/}).check();
  assert.equal(await page.locator('[data-edge-type="memberships"]').count(),2);
  assert.equal(await page.locator('[data-edge-type="replacements"]').count(),1);
  await page.getByRole('checkbox',{name:/^Использование/}).uncheck();assert.equal(await page.locator('[data-edge-type="uses"]').count(),0);
  await page.getByRole('checkbox',{name:/^Использование/}).check();
  console.log('PASS hierarchy, branch/context boundaries, tree selection/folding, layers, typed node/edge selection');

  await choose('resource:pg143');await click('100%');await click('К выбранному');
  const box=await node('resource:pg143').boundingBox();
  await page.mouse.move(box.x+80,box.y+35);await page.mouse.down();await page.mouse.move(box.x+160,box.y+80,{steps:8});await page.mouse.up();
  const dragged=await position('resource:pg143');samePoint(dragged,{x:initial.x+80,y:initial.y+45});
  assert.equal((await camera()).scale,1);await unchanged(graph,draft.id);
  assert.doesNotMatch(await page.locator('#status').innerText(),/не сохранено/);
  await node('resource:pg143').focus();await page.keyboard.press('ArrowRight');samePoint(await position('resource:pg143'),{x:dragged.x+10,y:dragged.y});
  await click('Отменить перемещение');samePoint(await position('resource:pg143'),dragged);
  const draggedBox=await node('resource:pg143').boundingBox();
  await page.mouse.move(draggedBox.x+70,draggedBox.y+30);await page.mouse.down();await page.mouse.move(draggedBox.x+100,draggedBox.y+60,{steps:4});await page.keyboard.press('Escape');await page.mouse.up();
  samePoint(await position('resource:pg143'),dragged);
  const free=await freePoint(),beforePan=await camera();
  await page.mouse.move(free.x,free.y);await page.mouse.down();await page.mouse.move(free.x+25,free.y+35,{steps:5});await page.mouse.up();
  samePoint(await camera(),{x:beforePan.x+25,y:beforePan.y+35});
  const afterPan=await camera();await click('Люди');await click('Граф связей');
  samePoint(await camera(),afterPan);samePoint(await position('resource:pg143'),dragged);
  const beforeZoom=await camera();await click('Уменьшить масштаб');assert.ok((await camera()).scale<beforeZoom.scale);
  const stored=await camera();await page.reload();
  await page.getByRole('group',{name:'Граф ресурсов и связей',exact:true}).waitFor();
  samePoint(await position('resource:pg143'),dragged);samePoint(await camera(),stored);assert.equal((await camera()).scale,stored.scale);
  await click('Вписать всё');
  const bounds=await page.locator('.graph-surface').boundingBox();
  for(const element of await page.locator('[data-node-key]').all()) {
    const rect=await element.boundingBox();assert.ok(rect.x>=bounds.x-1&&rect.y>=bounds.y-1&&rect.x+rect.width<=bounds.x+bounds.width+1&&rect.y+rect.height<=bounds.y+bounds.height+1,'fit must include every card');
  }
  const wheelStart=await camera(),wheelPoint=await freePoint();
  await page.mouse.move(wheelPoint.x,wheelPoint.y);await page.mouse.wheel(0,80);
  await page.waitForFunction(scale=>Number(document.querySelector('.graph-surface svg').dataset.scale)<scale,wheelStart.scale);
  await choose('resource:pg143');await page.getByText('Положение узла',{exact:true}).click();
  await page.locator('[data-coordinate="x"]').fill(String(dragged.x+20));
  await page.getByRole('button',{name:'Переместить',exact:true}).click();samePoint(await position('resource:pg143'),{x:dragged.x+20,y:dragged.y});
  await click('Отменить перемещение');samePoint(await position('resource:pg143'),dragged);
  await page.setViewportSize({width:720,height:1000});
  await page.waitForFunction(()=>document.querySelector('.graph-surface svg').viewBox.baseVal.width<720);
  assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=window.innerWidth),'graph must not overflow page');
  samePoint(await position('resource:pg143'),dragged);
  await page.setViewportSize({width:1600,height:1000});
  await click('Автораскладка');samePoint(await position('resource:pg143'),initial);
  await unchanged(graph,draft.id);
  const after=(await api('/admin/versions/graph-version/calculate','POST',request)).result;
  assert.deepEqual(after.Ready,baseline.Ready);assert.equal(after.SelectedLayoutID,baseline.SelectedLayoutID);
  console.log('PASS mouse/keyboard/undo/Escape, pan/zoom/fit, navigation/reload persistence, resize, unchanged catalog/route');

  await choose('resource:it-root');await click('Добавить связь');
  let dialog=page.getByRole('dialog');await dialog.getByRole('combobox',{name:'Тип связи',exact:true}).selectOption('parent');
  assert.equal(await dialog.getByRole('combobox',{name:'Структурный родитель',exact:true}).locator('option[value="pg143"]').count(),0,'self/descendant parent excluded');await dialog.getByRole('button',{name:'Отмена',exact:true}).click();
  assert.doesNotMatch(await page.locator('#status').innerText(),/не сохранено/);
  await choose('resource:pg143');await click('Добавить связь');dialog=page.getByRole('dialog');
  await dialog.getByRole('combobox',{name:'Бизнес-роль',exact:true}).selectOption('technical_owner');
  await dialog.getByRole('combobox',{name:'Кого назначить',exact:true}).selectOption('person');
  await dialog.getByRole('combobox',{name:'Человек или группа',exact:true}).selectOption('anna');
  await dialog.getByRole('button',{name:'Применить к черновику',exact:true}).click();await notice('изменение в черновике');
  await unchanged(graph,draft.id);assert.match(await page.locator('#status').innerText(),/не сохранено/);
  await click('Сохранить весь граф');await notice('Сохранено');
  const saved=await api('/admin/drafts/'+draft.id);
  assert.equal(saved.graph.assignments.length,graph.assignments.length+1);
  assert.deepEqual((await api('/admin/active/graph')).active.graph,graph);
  await choose('resource:pg143');
  await page.locator('.graph-inspector').getByRole('button',{name:/Назначение: Технический владелец: Анна →/}).click();
  await click('Изменить связь');dialog=page.getByRole('dialog');
  await dialog.getByRole('combobox',{name:'Бизнес-роль',exact:true}).selectOption('security');
  await dialog.getByRole('button',{name:'Применить к черновику',exact:true}).click();await notice('изменение в черновике');
  await click('Удалить связь');await page.getByRole('dialog').getByRole('button',{name:'Отмена',exact:true}).click();
  assert.match(await page.locator('.graph-inspector').innerText(),/Назначение: Безопасность/);
  await click('Удалить связь');await page.getByRole('dialog').getByRole('button',{name:'Удалить связь',exact:true}).click();await notice('Связь удалена');
  async function temporaryRelation(type,key,fields,link) {
    await choose(key);await click('Добавить связь');
    const dialog=page.getByRole('dialog');await dialog.getByRole('combobox',{name:'Тип связи',exact:true}).selectOption(type);
    for(const [label,value]of Object.entries(fields))await dialog.getByRole('combobox',{name:label,exact:true}).selectOption(value);
    await dialog.getByRole('button',{name:'Применить к черновику',exact:true}).click();await notice('изменение в черновике');
    assert.equal(await page.locator(`[data-layer="${type}"]`).isChecked(),true,'new relationship layer must become visible');
    await page.locator('.graph-inspector').getByRole('button',{name:link}).click();
    await click('Удалить связь');await page.getByRole('dialog').getByRole('button',{name:'Удалить связь',exact:true}).click();await notice('Связь удалена');
  }
  await temporaryRelation('parent','resource:anna',{'Структурный родитель':'it-root'},/Структурный родитель → потомок: ИТ → Ресурс с UID человека/);
  await temporaryRelation('uses','resource:billing-child',{'Используемый ресурс':'payments'},/Использует.*Потомок внешней системы → Платёжные данные/);
  await temporaryRelation('memberships','group:db-owners',{'Человек':'requester'},/Участник группы: Заявитель → Владельцы базы/);
  await temporaryRelation('replacements','person:requester',{'Замещающий человек':'boris'},/Персональный заместитель: Заявитель → Борис/);
  await click('Сохранить весь граф');await notice('Сохранено');
  assert.deepEqual((await api('/admin/drafts/'+draft.id)).graph,graph);
  assert.deepEqual(errors,[]);
  if(process.env.UI_EVIDENCE_DIR){await click('Расширить граф');await click('Вписать всё');await page.screenshot({path:process.env.UI_EVIDENCE_DIR+'/graph-overview.png',fullPage:true});await click('Показать панели');await choose('resource:pg143');await click('Показать эту ветвь');await click('Вписать всё');await page.screenshot({path:process.env.UI_EVIDENCE_DIR+'/graph-branch.png',fullPage:true});}
  console.log('PASS explicit draft edits, cycle guard, cancel, save, edit/delete relationships, published immutability; no browser errors');
}catch(error){console.error(await page.locator('body').innerText().catch(()=>'<unavailable>'));throw error;}
finally{await browser.close();}

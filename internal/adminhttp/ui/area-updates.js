const node=(tag,text='',cls='')=>{const n=document.createElement(tag);n.textContent=text;n.className=cls;return n;};
const kinds={added:'Добавлено',removed:'Удалено',changed:'Изменено'};
const collections={policies:'Политика',layouts:'Схема',categories:'Категория',common_stages:'Защищённый этап',groups:'Группа',memberships:'Состав группы',assignments:'Назначение согласующих',roles:'Роль',replacement_templates:'Замены',replacements:'Заместитель',uses:'Связь использования'};
export function mountAreaUpdates(root,{state,api}){
 const section=node('section','','card area-updates');section.append(node('h2','Изменения требований моей области'));root.append(section);
 const account=state.session?.user?.id;if(!account)return;
 const key='router-requirements-seen:'+account;
 const content=node('div','Читаем опубликованные изменения…');section.append(content);
 const refresh=node('button','Обновить изменения требований','action secondary');refresh.onclick=()=>load(true);section.append(refresh);
 async function load(force=false){
  refresh.disabled=true;
  try{const since=localStorage.getItem(key)||'',cacheKey=account+':'+since;if(force||state.areaUpdatesCache?.key!==cacheKey)state.areaUpdatesCache={key:cacheKey,promise:api('/admin/area-updates?since='+encodeURIComponent(since)+'&refresh='+Date.now())};const data=await state.areaUpdatesCache.promise;if(!section.isConnected)return;
   content.replaceChildren(node('p','Опубликованная версия: '+data.active_version_id,'source-label'));
   if(!data.updates.length){content.append(node('p',data.before_version_id===data.active_version_id?'Новых изменений после вашего ознакомления нет.':'В сравнении опубликованных версий изменений требований вашей области не найдено.'));}
   else {content.append(node('p',`Изменились требования или настройки, доступные вашей области: ${data.updates.length}. Проверьте знакомые заявки и примеры. Новая версия уже действует; это уведомление не является рассмотрением PR.`,'order-warning'));
    for(const item of data.updates){const row=node('div','','subcard');row.append(node('strong',`${kinds[item.kind]} · ${collections[item.collection]||item.collection} · ${item.name}`));if(item.resource_ids?.length)row.append(node('p','Ресурсы вашей области: '+item.resource_ids.map(id=>state.graph?.resources?.find(r=>r.id===id)?.name||id).join(', ')));content.append(row);}
   }
   if(data.before_version_id)content.append(node('p','Сравнение: '+data.before_version_id+' → '+data.active_version_id,'hint'));
   content.append(node('p','Уведомление сообщает об изменении определения. Его влияние на конкретный доступ, срок и цель уточняйте расчётом заявки.','hint'));
   const ack=node('button','Я ознакомился с опубликованной версией','action secondary');ack.onclick=()=>{localStorage.setItem(key,data.active_version_id);load(true);};content.append(ack);
  }catch(e){if(section.isConnected)content.textContent='Изменения требований не прочитаны: '+e.message;}finally{refresh.disabled=false;}
 }
 load();
}

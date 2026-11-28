// Учебное распределение существующего enterprise-demo-v2.
// Генератор ничего не записывает: результат сначала передают в preview.
export function configuration(graph) {
  const areas = [
    {id:'it', name:'IT-инфраструктура', root_id:'technology', expose_name:true},
    {id:'redis', name:'Redis', parent_id:'it', root_id:'redis', expose_name:true},
    {id:'warehouses', name:'Склады и логистика', root_id:'operations', expose_name:false},
    {id:'finance', name:'Финансы', root_id:'finance', expose_name:false},
  ];
  const grants = [];
  const give = (account, area, admin=false, descendants=false) => grants.push({
    account_id:account, area_id:area, descendants, view:true, edit:true,
    review:admin, publish:admin, delegate:admin, related:true,
  });
  give('editor1','it',false,true);
  give('editor2','it',false,true);
  give('it-admin','it',true,true);
  give('redis-admin','redis',true);
  give('redis-editor','redis');
  give('warehouse-admin','warehouses',true);
  give('warehouse-editor','warehouses');
  give('finance-admin','finance',true);
  give('finance-editor','finance');

  const owners = {resources:{}, categories:{}, layouts:{}, groups:{}, policies:{}, people:{}};
  const byCategory = id => ['database','platform','storage','structural'].includes(id) ? 'it'
    : ['warehouse','equipment','vehicle'].includes(id) ? 'warehouses'
    : id==='finance_operation' ? 'finance' : 'system';
  for (const r of graph.resources) {
    owners.resources[r.id] = under(graph,r.id,'redis') ? 'redis'
      : under(graph,r.id,'technology') ? 'it'
      : under(graph,r.id,'operations') ? 'warehouses'
      : under(graph,r.id,'finance') ? 'finance' : 'system';
  }
  for (const category of graph.categories) owners.categories[category.id] = byCategory(category.id);
  for (const layout of graph.layouts) {
    const bound = graph.resources.filter(r => r.layout_id===layout.id
      || Object.values(r.access_layout_ids||{}).includes(layout.id));
    owners.layouts[layout.id] = bound.some(r=>r.id.includes('redis')) ? 'redis'
      : bound.length ? byCategory(bound[0].category_id) : 'it';
  }
  // Общие группы остаются под центральным управлением: назначение локально
  // не должно позволять менять состав группы для остальных потребителей.
  for (const group of graph.groups) owners.groups[group.id] = 'system';
  for (const policy of graph.policies) {
    const category = policy.conditions?.find(c=>c.kind==='category_eq')?.value;
    const exact = policy.conditions?.find(c=>c.kind==='resource_eq')?.value;
    const root = policy.resource_scope?.root_id;
    owners.policies[policy.id] = exact ? owners.resources[exact]||'system'
      : root && under(graph,root,'redis') ? 'redis' : byCategory(category);
  }
  for (const person of graph.people) owners.people[person.id] = 'it';

  const category_access = [];
  for (const category of graph.categories) {
    for (const area of areas) {
      const owned = owners.categories[category.id]===area.id;
      const used = graph.resources.some(r => r.category_id===category.id
        && (r.id===area.root_id || under(graph,r.id,area.root_id)));
      if (owned || used) category_access.push({category_id:category.id, area_id:area.id});
    }
  }
  const requester = graph.people.find(p=>p.name.includes('Алексей'));
  const reference_access = requester ? areas.map(a=>({collection:'people', id:requester.id, area_id:a.id})) : [];
  return {enabled:true, reference_access, chiefs:['admin','chief2'], areas, grants, owners, category_access};
}
function under(graph,id,root) {
  const seen = new Set();
  while (id && !seen.has(id)) {
    seen.add(id);
    if (id===root) return true;
    id=graph.resources.find(r=>r.id===id)?.parent_id;
  }
  return false;
}

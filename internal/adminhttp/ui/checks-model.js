import {reviewChanges} from './route-model.js';
export function checkSummary(preview){
 if(preview.check_summary)return preview.check_summary;
 const cases=preview.cases||[],counts={total:cases.length,passed:cases.filter(c=>c.passed).length,failed:cases.filter(c=>!c.passed).length,changed:cases.filter(c=>c.active_unavailable||reviewChanges(c).length).length};
 return {global:counts,visible:counts,other:{total:0,passed:0,failed:0,changed:0}};
}
export function summaryLines(preview){
 const s=checkSummary(preview),lines=[`Обязательные проверки всей системы: ${s.global.passed}/${s.global.total} — ${preview.passed?'пройдены':'не пройдены'}`];
 if(preview.scoped_cases){lines.push(`Ваша область: ${s.visible.passed}/${s.visible.total} — ошибок ${s.visible.failed}`,`Остальные проверки: ${s.other.passed}/${s.other.total} — ошибок ${s.other.failed}; подробности ограничены вашими правами`);}
 lines.push(`Изменения маршрутов в вашей области: ${s.visible.changed}${preview.scoped_cases?`; в остальных проверках: ${s.other.changed}`:''}`);
 if(s.other.failed)lines.push('Публикация заблокирована: не пройдены обязательные проверки другой области.');
 lines.push('Пройденная проверка означает соответствие ожиданию. Она не означает отсутствие изменений маршрута.');
 return lines;
}

// Keep the raw duration until submission. In particular, invalid input must
// never become an omitted duration and change which policies apply.
export function parseDuration(raw) {
  const text = String(raw ?? '').trim();
  if (!text) return {value: undefined};
  if (!/^\d+$/.test(text)) return {error: 'Введите положительное целое число дней.'};
  const value = Number(text);
  if (!Number.isSafeInteger(value) || value < 1 || value > 4294967295) {
    return {error: 'Срок должен быть от 1 до 4 294 967 295 дней.'};
  }
  return {value};
}

export function availableAccessTypes(graph, resourceID) {
  const resource = graph.resources?.find(item => item.id === resourceID);
  const category = graph.categories?.find(item => item.id === resource?.category_id);
  return (category?.access_types || []).filter(item => !resource.disabled_access_type_ids?.includes(item.id));
}

export function initialTestRequest(graph) {
  const resourceID = graph.resources?.find(item => item.requestable)?.id || '';
  return {
    requester_id: graph.people?.[0]?.id || '',
    resource_id: resourceID,
    access_type_id: availableAccessTypes(graph, resourceID)[0]?.id || '',
    purpose: '',
    duration_days: ''
  };
}

export function buildTestRequest(input, graph) {
  const errors = {};
  if (!graph.people?.some(item => item.id === input.requester_id)) errors.requester_id = 'Выберите получателя доступа.';
  if (!graph.resources?.some(item => item.id === input.resource_id && item.requestable)) errors.resource_id = 'Выберите ресурс, доступный для заявки.';
  if (!availableAccessTypes(graph, input.resource_id).some(item => item.id === input.access_type_id)) errors.access_type_id = 'Выберите доступный вид доступа.';
  if (input.purpose.trim() !== input.purpose) errors.purpose = 'Укажите код цели без пробелов в начале и конце.';
  const duration = parseDuration(input.duration_days);
  if (duration.error) errors.duration_days = duration.error;
  if (Object.keys(errors).length) return {errors};
  const request = {
    requester_id: input.requester_id,
    resource_id: input.resource_id,
    access_type_id: input.access_type_id,
    purpose: input.purpose
  };
  if (duration.value !== undefined) request.duration_days = duration.value;
  return {request, errors};
}

export function absenceValues(record) {
  return {person_id: record.person_id, starts_on: record.starts_on, ends_on: record.ends_on};
}

export function sameAbsenceValues(left, right) {
  return !!left && !!right && ['person_id', 'starts_on', 'ends_on'].every(key => left[key] === right[key]);
}

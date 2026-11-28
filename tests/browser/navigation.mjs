// All regression scenarios use the same operator-facing hierarchy. Old test
// labels map to the five sections; collection editors remain reachable locally.
export async function navigate(page,label) {
  const click=label=>page.getByRole('button',{name:label,exact:true}).click();
  const main={'Черновики':'Конфигурации','Конфигурации':'Конфигурации','Проверка и публикация':'Проверки','Проверки':'Проверки','Отсутствия':'Доступность','Доступность':'Доступность','Каталог и граф':'Каталог и граф','Правила маршрута':'Правила маршрута'};
  if(main[label]){await click(main[label]);return true;}
  if(['Ресурсы','Люди','Группы','Граф связей','Категории','Бизнес-роли','Членство','Назначения','Использование','Замены'].includes(label)){
    await click('Каталог и граф');
    if(['Категории','Бизнес-роли'].includes(label))await click('Справочники');
    if(['Членство','Назначения','Использование','Замены'].includes(label))await page.locator('.workspace-all-relations').evaluate(details=>details.open=true);
    await click(label);return true;
  }
  if(['Схемы маршрута','Политики','Шаблоны замен'].includes(label)){await click('Правила маршрута');await click(label);return true;}
  return false;
}

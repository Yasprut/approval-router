"""Rebuild the fictional approval teams in catalog.json; resource/rule IDs stay stable.

This edits the example file only. It does not import or overwrite operator drafts.
Generated roster IDs are stable, making repeated runs deterministic.
"""
import json
from pathlib import Path

catalog_file = Path(__file__).with_name('catalog.json')
graph = json.loads(catalog_file.read_text())
graph['people'] = [person for person in graph['people'] if not person['id'].startswith('staff-')]
graph['groups'] = [group for group in graph['groups'] if not group['id'].startswith('team-')]
graph['memberships'] = [member for member in graph['memberships'] if not member['group_id'].startswith('team-')]
graph['replacements'] = [replacement for replacement in graph['replacements'] if not replacement['id'].startswith('team-replacement-')]
graph['assignments'] = [assignment for assignment in graph['assignments'] if not assignment['id'].startswith('team-org-')]

first_names = ['Артём', 'Дарья', 'Леонид', 'Полина', 'Марк', 'Алиса', 'Илья', 'Виктория',
               'Николай', 'София', 'Матвей', 'Екатерина', 'Георгий', 'Кира', 'Давид', 'Анастасия',
               'Оскар', 'Лина', 'Хенрик', 'Майя', 'Адам', 'Зофия', 'Ноа', 'Леа',
               'Итан', 'Хлоя', 'Лиам', 'Амелия', 'Логан', 'Грейс', 'Оливер', 'Шарлотта']
last_names = ['Лазарев', 'Мельников', 'Данилов', 'Шульц', 'Каминский', 'Андерсон', 'Картер', 'Чен']
roster_index = 0
teams = {}


def replacement(link_id, person, substitute, kind):
    if any(link['person_id'] == person and link['replacement_person_id'] == substitute and link['kind'] == kind
           for link in graph['replacements']):
        return
    graph['replacements'].append({'id': link_id, 'person_id': person,
                                  'replacement_person_id': substitute, 'kind': kind})


def team(key, name, job, manager, size=4, existing=()):
    global roster_index
    group_id = 'team-' + key
    members = list(existing)
    graph['groups'].append({'id': group_id, 'name': name})
    for index in range(size - len(members)):
        person_id = f'staff-{key}-{index + 1}'
        full_name = first_names[roster_index % len(first_names)] + ' ' + last_names[roster_index // len(first_names)]
        roster_index += 1
        graph['people'].append({'id': person_id, 'name': f'{full_name} · {job}'})
        members.append(person_id)
        replacement('team-replacement-' + person_id, person_id, manager, 'manager')
    for person_id in members:
        graph['memberships'].append({'id': f'member-{group_id}-{person_id}', 'group_id': group_id, 'person_id': person_id})
    # A personal deputy is explicit; the template still controls when it is used.
    for index, person_id in enumerate(members):
        replacement(f'team-replacement-{group_id}-{person_id}', person_id, members[(index + 1) % len(members)], 'delegate')
    teams[key] = group_id
    return group_id


# Committees of responsible people, rather than one global group per role.
for key, label, manager, size in [
    ('db-payments', 'DBA · Payments', 'db-lead', 4), ('db-inventory', 'DBA · Inventory', 'db-lead', 4),
    ('db-development', 'DBA · Development', 'db-lead', 4), ('db-experiments', 'DBA · Experiments', 'db-lead', 3),
    ('db-platform', 'PostgreSQL · владельцы платформы', 'db-lead', 3), ('db-integration', 'DBA · Integration', 'db-lead', 3)]:
    team(key, label, 'DBA ' + label.split('·')[-1].strip(), manager, size)

service_teams = {}
for resource, label, manager, existing in [
    ('order-service', 'Orders', 'app-olga', ('app-olga',)), ('catalog-service', 'Catalog', 'app-olga', ()),
    ('checkout-service', 'Checkout', 'app-denis', ()), ('billing-service', 'Billing', 'app-denis', ('app-denis',)),
    ('customer-service', 'Customer Support', 'app-ira', ('app-ira',)), ('wms-service', 'WMS', 'warehouse-app', ('warehouse-app',)),
    ('tracking-service', 'Tracking', 'warehouse-app', ()), ('redis-sessions', 'Redis', 'cto', ()),
    ('k8s-eu-prod', 'Kubernetes EU', 'cto', ('sre-lara',)), ('k8s-na-prod', 'Kubernetes NA', 'cto', ('sre-max',)),
    ('iam', 'Identity', 'ciso', ()), ('siem', 'SOC / SIEM', 'ciso', ('security-mina', 'security-oleg'))]:
    service_teams[resource] = team('service-' + resource, label + ' · владельцы сервиса', label, manager, 4, existing)

for domain, label, manager in [('orders', 'Commerce / Orders', 'ciso'), ('payments', 'Commerce / Payments', 'ciso'),
                               ('platform', 'Cloud', 'ciso'), ('data', 'Analytics', 'ciso'), ('finance', 'Finance', 'ciso'),
                               ('eu', 'Logistics EU', 'ciso'), ('na', 'Logistics NA', 'ciso')]:
    team('security-' + domain, 'ИБ · ' + label, 'ИБ ' + label, manager, 3)
    team('privacy-' + domain, 'Защита данных · ' + label, 'защита данных ' + label, 'privacy', 2)
    team('compliance-' + domain, 'Внутренний контроль · ' + label, 'контроль ' + label, 'compliance', 2)

for resource, label, manager in [('bucket-orders', 'Orders Archive', 'sre-lara'), ('bucket-images', 'Product Images', 'sre-max'),
                                  ('bucket-audit', 'Audit Evidence', 'data-lead')]:
    team('storage-' + resource, 'Эксплуатация · ' + label, 'SRE ' + label, manager, 4)

for resource, label in [('ledger', 'Главная книга'), ('revenue-mart', 'Выручка'),
                         ('customer-mart', 'Клиентская аналитика'), ('inventory-mart', 'Запасы')]:
    team('data-' + resource, 'Владельцы данных · ' + label, 'владелец данных ' + label, 'data-lead', 3)

finance_targets = ['ledger', 'seller-payouts', 'revenue-mart', 'customer-mart', 'inventory-mart',
                   'bank-payments', 'refunds', 'purchase-orders', 'ber1', 'wro1', 'sea1', 'dfw1', 'fleet-eu', 'fleet-na', 'last-mile']
for target in finance_targets:
    team('finance-' + target, 'Финансовый контроль · ' + target, 'финансовый контролёр ' + target, 'cfo', 2)
for target in ['bank-payments', 'refunds', 'purchase-orders']:
    team('execution-' + target, 'Ответственные за исполнение · ' + target, 'казначей' if target != 'purchase-orders' else 'закупки',
         'treasurer' if target != 'purchase-orders' else 'procurement-lead', 3)

for site, manager, region in [('ber1', 'ber-lead', 'eu'), ('wro1', 'wro-lead', 'eu'),
                              ('sea1', 'sea-lead', 'na'), ('dfw1', 'dfw-lead', 'na')]:
    for zone in ['receiving', 'storage', 'shipping']:
        team(site + '-' + zone, site.upper() + ' · ответственные зоны ' + zone, site.upper() + ' / ' + zone, manager, 3)
    team(site + '-equipment', site.upper() + ' · владельцы оборудования', site.upper() + ' / оборудование', manager, 3)
    team(site + '-maintenance', site.upper() + ' · инженеры обслуживания', site.upper() + ' / обслуживание', manager, 4)
    team(site + '-safety', site.upper() + ' · охрана труда', site.upper() + ' / охрана труда',
         'safety-' + region, 2, ('safety-eu',) if site == 'ber1' else ())
for target in ['fleet-eu', 'fleet-na', 'last-mile']:
    team(target, 'Диспетчеры · ' + target, 'диспетчер ' + target, 'fleet-lead', 4)

resources = {resource['id']: resource for resource in graph['resources']}


def domain(resource):
    key = resource['id']
    if key.startswith(('ber1', 'wro1')) or key in ['site-ber1', 'site-wro1', 'fleet-eu']:
        return 'eu'
    if key.startswith(('sea1', 'dfw1')) or key in ['site-sea1', 'site-dfw1', 'fleet-na', 'last-mile']:
        return 'na'
    if key in ['pg-payments-prod', 'checkout-service', 'billing-service']:
        return 'payments'
    if key in ['pg-orders-prod', 'pg-orders-dev', 'order-service', 'catalog-service', 'customer-service', 'bucket-orders', 'bucket-images']:
        return 'orders'
    if resource['category_id'] in ['dataset']:
        return 'data'
    if resource['category_id'] == 'finance_operation':
        return 'finance'
    return 'platform'


for assignment in graph['assignments']:
    resource = resources[assignment['resource_id']]
    key, role = resource['id'], assignment['role_id']
    subject = None
    if role == 'technical_owner':
        subject = {'pg-payments-prod': teams['db-payments'], 'pg-stock-prod': teams['db-inventory'],
                   'pg-orders-dev': teams['db-development'], 'pg-plain': teams['db-experiments'],
                   'pg-platform': teams['db-platform'], 'pg-unordered': teams['db-integration'],
                   'redis-sessions': service_teams['redis-sessions']}.get(key)
        if resource['category_id'] == 'storage':
            subject = teams['storage-' + key]
    elif role == 'system_owner':
        subject = service_teams.get(key)
    elif role in ['security_reviewer', 'privacy_reviewer', 'compliance_reviewer']:
        prefix = {'security_reviewer': 'security', 'privacy_reviewer': 'privacy', 'compliance_reviewer': 'compliance'}[role]
        subject = teams[prefix + '-' + domain(resource)]
    elif role == 'data_owner' and key != 'seller-payouts':
        subject = teams['data-' + key]
    elif role == 'finance_controller':
        target = key.replace('site-', '').split('-')[0] if resource['category_id'] in ['warehouse', 'equipment'] else key
        subject = teams['finance-' + target]
    elif role == 'treasury_approver':
        subject = teams['execution-' + key]
    elif role == 'warehouse_owner' and not key.startswith('site-'):
        subject = teams[key]
    elif role in ['equipment_owner', 'maintenance_owner', 'safety_reviewer']:
        site = key.split('-')[0]
        suffix = {'equipment_owner': 'equipment', 'maintenance_owner': 'maintenance', 'safety_reviewer': 'safety'}[role]
        subject = teams[site + '-' + suffix]
    elif role == 'fleet_owner':
        subject = teams[key]
    elif role == 'business_owner' and key == 'pg-stock-prod':
        assignment['subject_kind'], assignment['subject_id'] = 'person', 'warehouse-app'
    if subject:
        assignment['subject_kind'], assignment['subject_id'] = 'group', subject

# Corporate coordination teams remain on structural departments, not every leaf.
for resource, role, group in [('org-atlas', 'business_owner', 'g-leadership'), ('cloud', 'technical_owner', 'g-sre'),
                               ('soc', 'security_reviewer', 'g-security'), ('governance', 'privacy_reviewer', 'g-privacy'),
                               ('governance', 'compliance_reviewer', 'g-compliance'), ('treasury', 'finance_controller', 'g-finance-control'),
                               ('analytics', 'data_owner', 'g-analytics'), ('eu', 'safety_reviewer', 'g-safety-eu'),
                               ('na', 'safety_reviewer', 'g-safety-na'), ('operations', 'maintenance_owner', 'g-maintenance'),
                               ('analytics', 'compliance_reviewer', teams['compliance-data']),
                               ('finance', 'privacy_reviewer', teams['privacy-finance']),
                               ('finance', 'compliance_reviewer', teams['compliance-finance']),
                               *[(region, role, teams[prefix + '-' + region]) for region in ['eu', 'na']
                                 for prefix, role in [('security', 'security_reviewer'), ('privacy', 'privacy_reviewer'),
                                                      ('compliance', 'compliance_reviewer')]]]:
    graph['assignments'].append({'id': f'team-org-{resource}-{role}', 'resource_id': resource,
                                 'role_id': role, 'subject_kind': 'group', 'subject_id': group})

for group in graph['groups']:
    if group['id'] == 'g-dba':
        group['name'] = 'DBA · Orders production'
    elif group['id'] == 'g-finance-data':
        group['name'] = 'Владельцы данных · Seller Payouts'

catalog_file.write_text(json.dumps(graph, ensure_ascii=False, indent=2) + '\n')
print({key: len(value) for key, value in graph.items() if isinstance(value, list)})

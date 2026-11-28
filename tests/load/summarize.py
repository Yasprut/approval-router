"""Summarize router-load reports without treating rejections as throughput."""
import json
import pathlib
import sys

for arg in sys.argv[1:]:
    p = pathlib.Path(arg)
    r = json.loads(p.read_text())
    if 'Outcomes' not in r:
        continue
    metrics = [s for s in r['Metrics'] if not s.get('error')]
    first, last = metrics[0]['values'], metrics[-1]['values']
    def delta(key):
        total = 0
        previous = metrics[0]['values'].get(key, 0)
        for sample in metrics[1:]:
            current = sample['values'].get(key, 0)
            total += current - previous if current >= previous else current
            previous = current
        return total
    cpu = delta('process_cpu_seconds_total') / (metrics[-1]['at_seconds'] - metrics[0]['at_seconds'])
    rss = [s['values'].get('process_resident_memory_bytes', 0)/2**20 for s in metrics]
    calls = delta('router_request_openfga_calls_sum{operation="grpc_route"}')
    admitted = sum(v['count'] for k,v in r['Outcomes'].items() if k in ('ready', 'unresolved'))
    print(p.name, json.dumps({
        'rate': r['Rate'], 'sent': r['Sent'], 'drops': r['GeneratorCapDrops']+r['SchedulerDrops'],
        'bad': r['BadReplies'], 'outcomes': r['Outcomes'],
        'calculated_per_second': admitted/r['DurationSeconds'],
        'fga_calls_per_calculated': calls/admitted if admitted else None,
        'router_cpu_cores': round(cpu,3), 'rss_mib_min_max_end': [round(min(rss),1),round(max(rss),1),round(rss[-1],1)],
        'pool_waits':delta('router_db_acquire_waits_total'),
        'max_active_routes':max(s['values'].get('router_operations_active{operation="grpc_route"}',0) for s in metrics),
        'max_waiting_fga':max(s['values'].get('router_operations_waiting{operation="openfga"}',0) for s in metrics),
        'versions':r['Versions'], 'events':r.get('events',[]),
    }, ensure_ascii=False))

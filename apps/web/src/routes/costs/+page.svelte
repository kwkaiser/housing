<script lang="ts">
	import { goto } from '$app/navigation';
	import CostChart, { type Point, type Series } from '#lib/components/CostChart.svelte';
	import { providerLabel, usd } from '#lib/format.ts';
	import { costRanges } from '#lib/ranges.ts';
	import type { PageProps } from './$types';

	let { data }: PageProps = $props();
	let c = $derived(data.costs);

	const providers: Series[] = [
		{ key: 'apify', label: 'Apify', color: 'var(--series-1)' },
		{ key: 'openrouter', label: 'OpenRouter', color: 'var(--series-2)' }
	];
	const running: Series[] = [{ key: 'total', label: 'Running total', color: 'var(--series-1)' }];

	let daily = $derived<Point[]>(c.days.map((d) => ({ day: d.day, values: { apify: d.apify_usd, openrouter: d.openrouter_usd } })));
	let cumulative = $derived.by<Point[]>(() => {
		let sum = 0;
		return c.days.map((d) => ({ day: d.day, values: { total: (sum += d.total_usd) } }));
	});
	let widest = $derived(Math.max(...c.collections.map((x) => x.total_usd), 0));
	let spentDays = $derived(c.days.filter((d) => d.total_usd > 0).length);

	function amount(n: number): string {
		return n ? usd(n) : '-';
	}

	function collectionName(id: string): string {
		return id || 'Profiles and other';
	}
</script>

<svelte:head><title>Costs · housing</title></svelte:head>

<div class="costs">
	<div class="page-head">
		<h1>Costs</h1>
		<select aria-label="Range" value={String(data.days)} onchange={(e) => goto(`/costs?days=${e.currentTarget.value}`)}>
			{#each costRanges as d (d)}<option value={String(d)}>Last {d} days</option>{/each}
		</select>
	</div>

	<div class="tiles">
		<div class="card tile">
			<span class="tile-label">Last {data.days} days</span>
			<span class="tile-value">{usd(c.total.total_usd)}</span>
			<span class="muted">{spentDays ? `${usd(c.total.total_usd / spentDays)} per day with spend` : 'Nothing charged'}</span>
		</div>
		{#each providers as p (p.key)}
			{@const v = p.key === 'apify' ? c.total.apify_usd : c.total.openrouter_usd}
			<div class="card tile">
				<span class="tile-label"><i style:background={p.color}></i>{p.label}</span>
				<span class="tile-value">{usd(v)}</span>
				<span class="muted">{c.total.total_usd ? `${((v / c.total.total_usd) * 100).toFixed(0)}% of spend` : '-'}</span>
			</div>
		{/each}
		<div class="card tile">
			<span class="tile-label">All time</span>
			<span class="tile-value">{usd(c.prior_usd + c.total.total_usd)}</span>
			<span class="muted">{usd(c.prior_usd)} before {c.from}</span>
		</div>
	</div>

	<section class="card panel">
		<div class="panel-head">
			<h2>Costs per day</h2>
			<ul class="legend">
				{#each providers as p (p.key)}<li><i style:background={p.color}></i>{p.label}</li>{/each}
			</ul>
		</div>
		<CostChart kind="bars" points={daily} series={providers} label="Daily charges by provider" />
	</section>

	<section class="card panel">
		<div class="panel-head">
			<h2>Accumulated expense</h2>
			<span class="muted">{usd(c.total.total_usd)} since {c.from}</span>
		</div>
		<CostChart kind="line" points={cumulative} series={running} label="Running total of charges" />
	</section>

	<section class="card panel">
		<div class="panel-head">
			<h2>Costs by collection</h2>
			<ul class="legend">
				{#each providers as p (p.key)}<li><i style:background={p.color}></i>{p.label}</li>{/each}
			</ul>
		</div>
		{#if c.collections.length}
			<table class="bars">
				<thead><tr><th>Collection</th><th class="bar-col"><span class="sr-only">Share</span></th><th class="num">Apify</th><th class="num">OpenRouter</th><th class="num">Total</th></tr></thead>
				<tbody>
					{#each c.collections as row (row.collection_id)}
						<tr>
							<td>
								{#if row.collection_id}<a href="/jobs?collection={encodeURIComponent(row.collection_id)}">{row.collection_id}</a>{:else}<span class="muted">{collectionName(row.collection_id)}</span>{/if}
							</td>
							<td class="bar-col">
								<div class="bar" style:width="{widest ? (row.total_usd / widest) * 100 : 0}%" title="{collectionName(row.collection_id)}: {usd(row.total_usd)}">
									{#if row.apify_usd > 0}<span style:flex-grow={row.apify_usd} style:background={providers[0].color}></span>{/if}
									{#if row.openrouter_usd > 0}<span style:flex-grow={row.openrouter_usd} style:background={providers[1].color}></span>{/if}
								</div>
							</td>
							<td class="num">{amount(row.apify_usd)}</td>
							<td class="num">{amount(row.openrouter_usd)}</td>
							<td class="num strong">{usd(row.total_usd)}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		{:else}
			<p class="muted">Nothing charged in this range.</p>
		{/if}
	</section>

	{#if c.items.length}
		<section class="card panel">
			<div class="panel-head"><h2>Actors and models</h2></div>
			<table>
				<thead><tr><th>Provider</th><th>Actor or model</th><th class="num">Runs or calls</th><th class="num">Cost</th></tr></thead>
				<tbody>
					{#each c.items as it (it.provider + it.item)}
						<tr>
							<td>{providerLabel(it.provider)}</td>
							<td>{it.item || '-'}</td>
							<td class="num">{it.charges.toLocaleString('en-US')}</td>
							<td class="num strong">{amount(it.cost_usd)}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</section>
	{/if}

	<details class="card panel">
		<summary>Daily table</summary>
		<table>
			<thead><tr><th>Day</th><th class="num">Apify</th><th class="num">OpenRouter</th><th class="num">Total</th><th class="num">Running total</th></tr></thead>
			<tbody>
				{#each c.days.toReversed() as d, i (d.day)}
					<tr>
						<td>{d.day}</td>
						<td class="num">{amount(d.apify_usd)}</td>
						<td class="num">{amount(d.openrouter_usd)}</td>
						<td class="num strong">{amount(d.total_usd)}</td>
						<td class="num">{usd(cumulative[c.days.length - 1 - i].values.total)}</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</details>
</div>

<style>
	.costs {
		--series-1: #257de0;
		--series-2: #f47230;
	}

	@media (prefers-color-scheme: dark) {
		.costs {
			--series-1: #338ced;
			--series-2: #e76624;
		}
	}

	.tiles {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 12rem), 1fr));
		gap: 0.75rem;
		margin: 0 0 1rem;
	}

	.tile {
		display: flex;
		flex-direction: column;
		gap: 0.15rem;
		padding: 0.9rem 1rem;
		font-size: 0.85rem;
	}

	.tile-label {
		font: var(--label);
		text-transform: uppercase;
		letter-spacing: 0.05em;
		color: var(--muted);
	}

	.tile-value {
		font-size: 1.6rem;
		font-weight: 700;
		letter-spacing: -0.01em;
		font-variant-numeric: tabular-nums;
	}

	.panel {
		margin: 0 0 1rem;
		padding: 1rem;
		overflow-x: auto;
	}

	.panel-head {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		justify-content: space-between;
		gap: 0.25rem 1rem;
		margin: 0 0 0.75rem;
	}

	.panel-head h2 {
		margin: 0;
		font-size: 1rem;
	}

	.legend {
		display: flex;
		gap: 1rem;
		margin: 0;
		padding: 0;
		list-style: none;
		font-size: 0.85rem;
		color: var(--muted);
	}

	i {
		display: inline-block;
		width: 0.65rem;
		height: 0.65rem;
		margin-right: 0.35rem;
		border-radius: 2px;
		vertical-align: baseline;
	}

	.num {
		text-align: right;
		font-variant-numeric: tabular-nums;
		white-space: nowrap;
	}

	.strong {
		font-weight: 600;
	}

	.bar-col {
		width: 40%;
		min-width: 6rem;
	}

	.bar {
		display: flex;
		gap: 2px;
		height: 0.9rem;
		min-width: 2px;
	}

	.bar span {
		flex-basis: 0;
		min-width: 2px;
	}

	.bar span:last-child {
		border-radius: 0 4px 4px 0;
	}

	summary {
		cursor: pointer;
		font-weight: 600;
	}

	details[open] summary {
		margin-bottom: 0.75rem;
	}

	.sr-only {
		position: absolute;
		width: 1px;
		height: 1px;
		overflow: hidden;
		clip-path: inset(50%);
	}
</style>

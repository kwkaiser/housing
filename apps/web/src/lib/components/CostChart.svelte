<script lang="ts" module>
	export type Series = { key: string; label: string; color: string };
	export type Point = { day: string; values: Record<string, number> };
</script>

<script lang="ts">
	import { providerLabel, usd } from '#lib/format.ts';

	let {
		points,
		series,
		kind,
		label
	}: {
		points: Point[];
		series: Series[];
		kind: 'bars' | 'line';
		label: string;
	} = $props();

	const height = 200;
	const pad = { top: 12, right: 12, bottom: 24, left: 48 };

	let width = $state(600);
	let hover = $state<number | null>(null);

	let totals = $derived(points.map((p) => series.reduce((sum, s) => sum + (p.values[s.key] ?? 0), 0)));
	let ticks = $derived(niceTicks(Math.max(...totals, 0)));
	let top = $derived(ticks.at(-1) ?? 1);
	let plotW = $derived(Math.max(width - pad.left - pad.right, 10));
	let plotH = height - pad.top - pad.bottom;
	let step = $derived(plotW / Math.max(points.length, 1));
	let barW = $derived(Math.max(Math.min(step - 2, 28), 1));

	function y(v: number): number {
		return pad.top + plotH - (v / top) * plotH;
	}

	function x(i: number): number {
		return pad.left + step * i + step / 2;
	}

	function niceTicks(max: number): number[] {
		if (max <= 0) return [0, 1];
		const raw = max / 4;
		const mag = 10 ** Math.floor(Math.log10(raw));
		const unit = [1, 2, 2.5, 5, 10].map((m) => m * mag).find((u) => u >= raw) ?? raw;
		const out = [];
		for (let v = 0; v < max + unit * 0.999; v += unit) out.push(Number(v.toFixed(6)));
		return out;
	}

	function tick(v: number): string {
		return Number.isInteger(v) ? `$${v}` : `$${v.toFixed(2)}`;
	}

	function shortDay(day: string): string {
		const [, m, d] = day.split('-');
		return `${Number(m)}/${Number(d)}`;
	}

	let labelEvery = $derived(Math.max(1, Math.ceil(points.length / Math.max(Math.floor(plotW / 56), 1))));

	function segments(i: number): { s: Series; y0: number; y1: number }[] {
		let base = 0;
		const out = [];
		for (const s of series) {
			const v = points[i].values[s.key] ?? 0;
			if (v <= 0) continue;
			out.push({ s, y0: y(base), y1: y(base + v) });
			base += v;
		}
		return out;
	}

	function rounded(cx: number, y0: number, y1: number, w: number, r: number): string {
		const h = y0 - y1;
		const rr = Math.min(r, h, w / 2);
		const l = cx - w / 2;
		return `M${l},${y0} V${y1 + rr} Q${l},${y1} ${l + rr},${y1} H${l + w - rr} Q${l + w},${y1} ${l + w},${y1 + rr} V${y0} Z`;
	}

	let linePath = $derived(points.map((_, i) => `${i ? 'L' : 'M'}${x(i)},${y(totals[i])}`).join(' '));
	let areaPath = $derived(points.length ? `${linePath} L${x(points.length - 1)},${y(0)} L${x(0)},${y(0)} Z` : '');

	function move(e: PointerEvent) {
		const rect = (e.currentTarget as SVGElement).getBoundingClientRect();
		const i = Math.floor((e.clientX - rect.left - pad.left) / step);
		hover = i >= 0 && i < points.length ? i : null;
	}

	let tipLeft = $derived(hover === null ? 0 : Math.min(Math.max(x(hover), 80), width - 80));
</script>

<div class="chart" bind:clientWidth={width}>
	<svg {width} {height} role="img" aria-label={label} onpointermove={move} onpointerleave={() => (hover = null)}>
		{#each ticks as t (t)}
			<line class="grid" x1={pad.left} x2={width - pad.right} y1={y(t)} y2={y(t)} />
			<text class="axis" x={pad.left - 6} y={y(t)} text-anchor="end" dominant-baseline="middle">{tick(t)}</text>
		{/each}
		{#each points as p, i (p.day)}
			{#if i % labelEvery === 0}
				<text class="axis" x={x(i)} y={height - 6} text-anchor="middle">{shortDay(p.day)}</text>
			{/if}
		{/each}
		{#if kind === 'bars'}
			{#each points as p, i (p.day)}
				{@const segs = segments(i)}
				{#each segs as seg, j (seg.s.key)}
					{#if j === segs.length - 1}
						<path d={rounded(x(i), seg.y0, seg.y1, barW, 4)} fill={seg.s.color} opacity={hover === null || hover === i ? 1 : 0.45} />
					{:else}
						<rect x={x(i) - barW / 2} y={seg.y1 + 2} width={barW} height={Math.max(seg.y0 - seg.y1 - 2, 0)} fill={seg.s.color} opacity={hover === null || hover === i ? 1 : 0.45} />
					{/if}
				{/each}
			{/each}
		{:else if points.length}
			<path d={areaPath} fill={series[0].color} opacity="0.12" />
			<path d={linePath} fill="none" stroke={series[0].color} stroke-width="2" stroke-linejoin="round" />
			{#if hover !== null}
				<line class="cross" x1={x(hover)} x2={x(hover)} y1={pad.top} y2={y(0)} />
				<circle cx={x(hover)} cy={y(totals[hover])} r="4.5" fill={series[0].color} stroke="var(--surface)" stroke-width="2" />
			{/if}
		{/if}
		<line class="base" x1={pad.left} x2={width - pad.right} y1={y(0)} y2={y(0)} />
	</svg>
	{#if hover !== null}
		{@const p = points[hover]}
		<div class="tip" style:left="{tipLeft}px">
			<strong>{p.day}</strong>
			{#if kind === 'bars'}
				{#each series as s (s.key)}
					<span><i style:background={s.color}></i>{providerLabel(s.key)} {usd(p.values[s.key] ?? 0)}</span>
				{/each}
				<span>Total {usd(totals[hover])}</span>
			{:else}
				<span>{usd(totals[hover])} so far</span>
			{/if}
		</div>
	{/if}
</div>

<style>
	.chart {
		position: relative;
		width: 100%;
		min-width: 0;
		overflow: hidden;
	}

	svg {
		display: block;
		touch-action: pan-y;
	}

	.grid {
		stroke: var(--line);
		stroke-width: 1;
	}

	.base {
		stroke: color-mix(in srgb, var(--muted) 50%, var(--line));
		stroke-width: 1;
	}

	.cross {
		stroke: var(--muted);
		stroke-width: 1;
		stroke-dasharray: 3 3;
	}

	.axis {
		fill: var(--muted);
		font-size: 11px;
		font-variant-numeric: tabular-nums;
	}

	.tip {
		position: absolute;
		top: 0;
		transform: translateX(-50%);
		display: flex;
		flex-direction: column;
		gap: 0.1rem;
		padding: 0.4rem 0.6rem;
		background: var(--surface);
		border: 1px solid var(--line);
		border-radius: var(--radius-sm);
		box-shadow: var(--shadow-lg);
		font-size: 0.8rem;
		font-variant-numeric: tabular-nums;
		white-space: nowrap;
		pointer-events: none;
	}

	.tip i {
		display: inline-block;
		width: 0.6rem;
		height: 0.6rem;
		margin-right: 0.35rem;
		border-radius: 2px;
	}
</style>

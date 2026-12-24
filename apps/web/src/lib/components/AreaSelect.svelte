<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import type { GeoJSONSource } from 'maplibre-gl';
	import XIcon from '@lucide/svelte/icons/x';
	import { api, call, type MapConfig, type Schemas } from '#lib/api/client.ts';
	import type { HousingMap } from '#lib/map/create.ts';
	import LayerPanel from './LayerPanel.svelte';

	type GeoPolygon = Schemas['Polygon'];
	type Sample = { screen: [number, number]; lnglat: [number, number] };

	let { config, areas = $bindable(), location = '' }: { config: MapConfig; areas: GeoPolygon[]; location?: string } = $props();

	const empty = { type: 'FeatureCollection' as const, features: [] };
	let el: HTMLDivElement;
	let hm = $state.raw<HousingMap>();
	let ready = $state(false);
	let drawing = $state(false);
	let fullscreen = $state(false);
	let lib: typeof import('#lib/map/create.ts');
	let samples: Sample[] = [];
	let pointer: number | undefined;
	let cleanupDrawing: (() => void) | undefined;
	let lastZip = '';
	let centerRequest = 0;
	let zip = $derived(location.match(/\b(\d{5})(?:-\d{4})?\b/)?.[1] ?? '');

	function renderAreas(list: GeoPolygon[] = areas) {
		const source = hm?.map.getSource<GeoJSONSource>('search-areas');
		source?.setData({
			type: 'FeatureCollection',
			features: list.map((area, i) => ({
				type: 'Feature',
				properties: { i },
				geometry: { type: 'Polygon', coordinates: area.coordinates }
			}))
		});
	}

	function renderDraft() {
		const source = hm?.map.getSource<GeoJSONSource>('search-area-draft');
		if (!source) return;
		if (samples.length < 2) {
			source.setData(empty);
			return;
		}
		const ring = samples.map((s) => s.lnglat);
		const closed = [...ring, ring[0]];
		source.setData({
			type: 'FeatureCollection',
			features: [
				{
					type: 'Feature',
					properties: {},
					geometry: ring.length < 3 ? { type: 'LineString', coordinates: ring } : { type: 'Polygon', coordinates: [closed] }
				}
			]
		});
	}

	function simplify(points: Sample[], tolerance: number): Sample[] {
		if (points.length <= 2) return points;
		const keep = new Uint8Array(points.length);
		keep[0] = 1;
		keep[points.length - 1] = 1;
		const stack: [number, number][] = [[0, points.length - 1]];
		while (stack.length) {
			const [start, end] = stack.pop()!;
			const [x1, y1] = points[start].screen;
			const [x2, y2] = points[end].screen;
			const dx = x2 - x1;
			const dy = y2 - y1;
			const len = Math.hypot(dx, dy);
			let maxDist = 0;
			let index = -1;
			for (let i = start + 1; i < end; i++) {
				const [x, y] = points[i].screen;
				const dist = len === 0 ? Math.hypot(x - x1, y - y1) : Math.abs(dy * x - dx * y + x2 * y1 - y2 * x1) / len;
				if (dist > maxDist) {
					maxDist = dist;
					index = i;
				}
			}
			if (maxDist > tolerance && index !== -1) {
				keep[index] = 1;
				stack.push([start, index], [index, end]);
			}
		}
		return points.filter((_, i) => keep[i]);
	}

	function screenArea(points: Sample[]): number {
		let sum = 0;
		for (let i = 0, j = points.length - 1; i < points.length; j = i++) {
			sum += points[j].screen[0] * points[i].screen[1] - points[i].screen[0] * points[j].screen[1];
		}
		return sum / 2;
	}

	function sample(e: PointerEvent, map: HousingMap['map']): Sample {
		const rect = map.getCanvas().getBoundingClientRect();
		const x = e.clientX - rect.left;
		const y = e.clientY - rect.top;
		const at = map.unproject([x, y]);
		return { screen: [x, y], lnglat: [at.lng, at.lat] };
	}

	function cancelDraft() {
		samples = [];
		pointer = undefined;
		renderDraft();
	}

	function finishDraft() {
		pointer = undefined;
		if (samples.length < 3) {
			cancelDraft();
			return;
		}
		const simplified = simplify(samples, 2);
		const ring = simplified.map((s) => s.lnglat);
		if (ring.length > 1 && ring[0][0] === ring[ring.length - 1][0] && ring[0][1] === ring[ring.length - 1][1]) ring.pop();
		if (ring.length < 3 || Math.abs(screenArea(simplified)) < 80) {
			cancelDraft();
			return;
		}
		const closed = [...ring, ring[0]];
		areas = [...areas, { type: 'Polygon', coordinates: [closed] }];
		samples = [];
		renderDraft();
	}

	function setDrawing(on: boolean) {
		if (drawing === on) return;
		drawing = on;
		const map = hm?.map;
		if (!map) return;
		if (!on) {
			cleanupDrawing?.();
			cleanupDrawing = undefined;
			return;
		}
		cancelDraft();
		map.dragPan.disable();
		map.touchZoomRotate.disable();
		map.getCanvas().style.cursor = 'crosshair';
		const container = map.getCanvasContainer();

		const onDown = (e: PointerEvent) => {
			if (e.pointerType === 'mouse' && e.button !== 0) return;
			e.preventDefault();
			e.stopPropagation();
			const canvas = map.getCanvas();
			canvas.setPointerCapture?.(e.pointerId);
			pointer = e.pointerId;
			samples = [sample(e, map)];
			renderDraft();
		};
		const onMove = (e: PointerEvent) => {
			if (pointer === undefined || e.pointerId !== pointer) return;
			e.preventDefault();
			e.stopPropagation();
			const next = sample(e, map);
			const last = samples[samples.length - 1];
			if (last && Math.hypot(next.screen[0] - last.screen[0], next.screen[1] - last.screen[1]) < 4) return;
			samples.push(next);
			renderDraft();
		};
		const onUp = (e: PointerEvent) => {
			if (pointer === undefined || e.pointerId !== pointer) return;
			e.preventDefault();
			e.stopPropagation();
			const canvas = map.getCanvas();
			if (canvas.hasPointerCapture?.(e.pointerId)) canvas.releasePointerCapture(e.pointerId);
			finishDraft();
		};
		const onCancel = (e: PointerEvent) => {
			if (pointer === undefined || e.pointerId !== pointer) return;
			cancelDraft();
		};

		container.addEventListener('pointerdown', onDown, { capture: true });
		window.addEventListener('pointermove', onMove, { capture: true });
		window.addEventListener('pointerup', onUp, { capture: true });
		window.addEventListener('pointercancel', onCancel, { capture: true });
		cleanupDrawing = () => {
			container.removeEventListener('pointerdown', onDown, { capture: true });
			window.removeEventListener('pointermove', onMove, { capture: true });
			window.removeEventListener('pointerup', onUp, { capture: true });
			window.removeEventListener('pointercancel', onCancel, { capture: true });
			map.dragPan.enable();
			map.touchZoomRotate.enable();
			if (map.getCanvas()) map.getCanvas().style.cursor = '';
			cancelDraft();
		};
	}

	function fitAreas() {
		const map = hm?.map;
		if (!map || !lib) return;
		const bounds = new lib.LngLatBounds();
		for (const area of areas) {
			for (const ring of area.coordinates) {
				for (const [lng, lat] of ring) bounds.extend([lng, lat]);
			}
		}
		if (!bounds.isEmpty()) map.fitBounds(bounds, { padding: { top: 60, bottom: 72, left: 40, right: 60 }, maxZoom: 15, duration: 0 });
	}

	function remove(i: number) {
		areas = areas.filter((_, j) => j !== i);
	}

	async function centerOnZip(code: string) {
		const request = ++centerRequest;
		try {
			const at = await call(api().GET('/api/v1/map/zip/{code}', { params: { path: { code } } }));
			if (request !== centerRequest || drawing) return;
			hm?.map.jumpTo({ center: [at.lng, at.lat], zoom: 13 });
		} catch {}
	}

	function toggleFullscreen() {
		fullscreen = !fullscreen;
		requestAnimationFrame(() => requestAnimationFrame(() => hm?.map.resize()));
	}

	function mount(createMap: typeof import('#lib/map/create.ts').createMap, loadLib: typeof import('#lib/map/create.ts')) {
		lib = loadLib;
		hm = createMap(el, config, { zoom: 4 });
		const map = hm.map;
		map.on('load', () => {
			const accent = getComputedStyle(document.documentElement).getPropertyValue('--accent').trim() || '#2563eb';
			map.addSource('search-areas', { type: 'geojson', data: empty });
			map.addSource('search-area-draft', { type: 'geojson', data: empty });
			map.addLayer({
				id: 'search-areas-fill',
				type: 'fill',
				source: 'search-areas',
				paint: { 'fill-color': accent, 'fill-opacity': 0.18 }
			});
			map.addLayer({
				id: 'search-areas-line',
				type: 'line',
				source: 'search-areas',
				paint: { 'line-color': accent, 'line-width': 2 }
			});
			map.addLayer({
				id: 'search-area-draft-fill',
				type: 'fill',
				source: 'search-area-draft',
				paint: { 'fill-color': accent, 'fill-opacity': 0.12 }
			});
			map.addLayer({
				id: 'search-area-draft-line',
				type: 'line',
				source: 'search-area-draft',
				paint: { 'line-color': accent, 'line-width': 2, 'line-dasharray': [2, 2] }
			});
			renderAreas();
			ready = true;
			const code = untrack(() => zip);
			lastZip = code;
			if (untrack(() => areas.length)) fitAreas();
			else if (code) void centerOnZip(code);
		});
	}

	onMount(() => {
		let gone = false;
		import('#lib/map/create.ts').then((m) => {
			if (!gone) mount(m.createMap, m);
		});
		return () => {
			gone = true;
			cleanupDrawing?.();
			cleanupDrawing = undefined;
			hm?.map.remove();
		};
	});

	$effect(() => {
		const list = areas;
		if (hm) renderAreas(list);
	});

	$effect(() => {
		const code = zip;
		if (!ready || code === lastZip) return;
		lastZip = code;
		if (!code) {
			centerRequest++;
			return;
		}
		void centerOnZip(code);
	});

	$effect(() => {
		if (!fullscreen) return;
		const onkeydown = (e: KeyboardEvent) => {
			if (e.key !== 'Escape') return;
			e.preventDefault();
			toggleFullscreen();
		};
		window.addEventListener('keydown', onkeydown);
		return () => window.removeEventListener('keydown', onkeydown);
	});
</script>

<div class="area-select" class:area-fullscreen={fullscreen}>
	<div class="map-frame">
		<div class="map" bind:this={el}></div>
		{#if hm}<div class="layers"><LayerPanel map={hm} {config} /></div>{/if}
		<div class="controls">
			<button type="button" class:primary={drawing} disabled={!ready} aria-pressed={drawing} onclick={() => setDrawing(!drawing)}>
				{drawing ? 'Stop drawing' : 'Draw area'}
			</button>
			<button type="button" disabled={!ready} aria-pressed={fullscreen} onclick={toggleFullscreen}>
				{fullscreen ? 'Exit full screen' : 'Full screen'}
			</button>
			{#if areas.length}
				<button type="button" onclick={() => (areas = [])}>Clear all</button>
			{/if}
		</div>
	</div>
	<p class="hint">
		{#if drawing}
			Drag on the map to encircle an area. You can draw as many areas as you like; listings outside all of them are excluded and not graded.
		{:else}
			Optionally draw one or more areas. Listings outside the drawn areas are excluded and not graded. The location search above still controls what sources fetch.
		{/if}
	</p>
	{#if areas.length}
		<ul class="areas">
			{#each areas as _, i (i)}
				<li>
					<span>Area {i + 1}</span>
					<button type="button" class="ghost" aria-label="Remove area {i + 1}" onclick={() => remove(i)}><XIcon size={14} /></button>
				</li>
			{/each}
		</ul>
	{/if}
</div>

<style>
	.map-frame {
		height: 22rem;
		max-height: 60vh;
	}

	.area-fullscreen .map-frame {
		position: fixed;
		inset: 0;
		z-index: 1000;
		height: 100dvh;
		max-height: none;
		border: 0;
		border-radius: 0;
	}

	.area-fullscreen .controls {
		bottom: calc(0.6rem + var(--safe-bottom));
	}

	:global(body:has(.area-fullscreen)) {
		overflow: hidden;
	}

	.layers {
		position: absolute;
		top: 0.6rem;
		left: 0.6rem;
		z-index: 3;
	}

	.controls {
		position: absolute;
		z-index: 3;
		right: 0.6rem;
		bottom: 0.6rem;
		left: 0.6rem;
		display: flex;
		flex-wrap: wrap;
		gap: 0.4rem;
		pointer-events: none;
	}

	.controls button {
		pointer-events: auto;
		box-shadow: var(--shadow-lg);
	}

	.hint {
		margin: 0.35rem 0 0;
		font-size: 0.8rem;
	}

	.areas {
		display: flex;
		flex-wrap: wrap;
		gap: 0.35rem;
		margin: 0.5rem 0 0;
		padding: 0;
		list-style: none;
	}

	.areas li {
		display: inline-flex;
		align-items: center;
		gap: 0.15rem;
		padding: 0.15rem 0.15rem 0.15rem 0.65rem;
		border: 1px solid var(--accent);
		border-radius: 999px;
		background: var(--accent-soft);
		font-size: 0.85rem;
	}

	.areas button {
		display: inline-grid;
		place-items: center;
		width: 1.6rem;
		min-height: 1.6rem;
		padding: 0;
		border-radius: 50%;
	}
</style>

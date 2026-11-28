import { api, need } from '#lib/api/client.ts';
import { shiftDay } from '#lib/format.ts';
import { costRanges } from '#lib/ranges.ts';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ fetch, url }) => {
	const days = costRanges.includes(Number(url.searchParams.get('days'))) ? Number(url.searchParams.get('days')) : 30;
	const from = shiftDay(new Date(), { days: 1 - days });
	const costs = await need(api(fetch).GET('/api/v1/costs', { params: { query: { from } } }));
	return { costs, days };
};

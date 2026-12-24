import { api, need } from '#lib/api/client.ts';
import { mapConfig } from '#lib/map/config.ts';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ fetch }) => {
	const client = api(fetch);
	const [meta, profiles, config] = await Promise.all([need(client.GET('/api/v1/meta')), need(client.GET('/api/v1/profiles')), mapConfig(fetch)]);
	return { meta, profiles, config };
};

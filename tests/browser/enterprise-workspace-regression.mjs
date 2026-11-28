// Both scenarios share a fresh enterprise project. Focus checks leave the
// catalog saved and unpublished; route checks then exercise explicit publication.
await import('./graph-focus-regression.mjs');
await import('./enterprise-regression.mjs');

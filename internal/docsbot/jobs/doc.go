// Package jobs holds the Most Files background workers on River: upload a
// document to the cloud, sync its title, category or content, trash a deleted
// file, and the periodic sweep of stuck uploads and syncs and purge of documents
// left without a category. Queue enqueues jobs inside the caller's transaction.
package jobs

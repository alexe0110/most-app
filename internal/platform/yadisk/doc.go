// Package yadisk is a minimal Yandex Disk client (scope cloud_api:disk.app_folder)
// built on the REST API — no SDK. Files live in the app folder as
// "app:/<category>/<name>"; that path is the file's remote id and changes with
// a move or rename. The client keeps no state: folders are created before use.
package yadisk

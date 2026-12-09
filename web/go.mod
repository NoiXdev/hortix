// web/ is its own empty Go module so that ./... in the hortix module skips
// web/node_modules, where some npm packages ship Go sources.
module github.com/noixdev/hortix/web

go 1.27

module github.com/hglasswater-boop/pyjson

// Reading and spelling JSON the way CPython does: which documents json.loads accepts (NaN, Infinity,
// lone surrogates, the integer conversion limit), what json.dumps writes back for one decoded number,
// and what repr() shows when a value reaches a message. Every answer here was read off the interpreter
// the application runs on (CPython 3.11.9 on Windows) and the records of those measurements are in
// evidence/, so the package is checked against production behaviour rather than against a description
// of it. This names the toolchain that verified them - the same one github_backup-go builds with - so
// that "green here" and "green there" mean the same build.
go 1.27.4

require github.com/hglasswater-boop/pytext v0.0.0-20261217020722-669abc5f583d

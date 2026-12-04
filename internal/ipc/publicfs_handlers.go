package ipc

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/weborpanel/webor/internal/helper"
	"github.com/weborpanel/webor/internal/sites"
)

func ipcTree(tree string) string {
	t, err := sites.NormalizeTree(tree)
	if err != nil {
		return sites.TreePublic
	}
	return t
}

func makeListPublicDir(ops *helper.Ops) HandlerFunc {
	return func(req Request, _ PeerCred) Response {
		var args ListPublicDirArgs
		if err := json.Unmarshal(req.Args, &args); err != nil {
			return Response{ID: req.ID, OK: false, Error: "invalid args: " + err.Error()}
		}
		if err := ValidateListPublicDirArgs(args); err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		entries, err := ops.ListTreeDir(args.Domain, ipcTree(args.Tree), args.Path)
		if err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		raw, err := json.Marshal(entries)
		if err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		return Response{ID: req.ID, OK: true, Message: string(raw)}
	}
}

func makeMkdirPublic(ops *helper.Ops) HandlerFunc {
	return func(req Request, _ PeerCred) Response {
		var args MkdirPublicArgs
		if err := json.Unmarshal(req.Args, &args); err != nil {
			return Response{ID: req.ID, OK: false, Error: "invalid args: " + err.Error()}
		}
		if err := ValidateMkdirPublicArgs(args); err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		tree := ipcTree(args.Tree)
		if err := ops.MkdirTree(args.Domain, tree, args.Path); err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		return Response{ID: req.ID, OK: true, Message: fmt.Sprintf("mkdir %s/%s", tree, args.Path)}
	}
}

func makeRenamePublic(ops *helper.Ops) HandlerFunc {
	return func(req Request, _ PeerCred) Response {
		var args RenamePublicArgs
		if err := json.Unmarshal(req.Args, &args); err != nil {
			return Response{ID: req.ID, OK: false, Error: "invalid args: " + err.Error()}
		}
		if err := ValidateRenamePublicArgs(args); err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		if err := ops.RenameTree(args.Domain, ipcTree(args.Tree), args.From, args.To); err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		return Response{ID: req.ID, OK: true, Message: fmt.Sprintf("renamed %s -> %s", args.From, args.To)}
	}
}

func makeCopyPublic(ops *helper.Ops) HandlerFunc {
	return func(req Request, _ PeerCred) Response {
		var args CopyPublicArgs
		if err := json.Unmarshal(req.Args, &args); err != nil {
			return Response{ID: req.ID, OK: false, Error: "invalid args: " + err.Error()}
		}
		if err := ValidateCopyPublicArgs(args); err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		if err := ops.CopyTree(args.Domain, ipcTree(args.Tree), args.From, args.To); err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		return Response{ID: req.ID, OK: true, Message: fmt.Sprintf("copied %s -> %s", args.From, args.To)}
	}
}

func makeDeletePublicPath(ops *helper.Ops) HandlerFunc {
	return func(req Request, _ PeerCred) Response {
		var args DeletePublicPathArgs
		if err := json.Unmarshal(req.Args, &args); err != nil {
			return Response{ID: req.ID, OK: false, Error: "invalid args: " + err.Error()}
		}
		if err := ValidateDeletePublicPathArgs(args); err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		tree := ipcTree(args.Tree)
		if err := ops.DeleteTreePath(args.Domain, tree, args.Path, args.Recursive); err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		return Response{ID: req.ID, OK: true, Message: fmt.Sprintf("deleted %s/%s", tree, args.Path)}
	}
}

func makeReadPublicFile(ops *helper.Ops) HandlerFunc {
	return func(req Request, _ PeerCred) Response {
		var args ReadPublicFileArgs
		if err := json.Unmarshal(req.Args, &args); err != nil {
			return Response{ID: req.ID, OK: false, Error: "invalid args: " + err.Error()}
		}
		if err := ValidateReadPublicFileArgs(args); err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		name, b64, size, err := ops.ReadTreeFileBase64(args.Domain, ipcTree(args.Tree), args.Path)
		if err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		raw, err := json.Marshal(map[string]any{"name": name, "size": size, "content_b64": b64})
		if err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		return Response{ID: req.ID, OK: true, Message: string(raw)}
	}
}

func makeExtractPublicArchive(ops *helper.Ops) HandlerFunc {
	return func(req Request, _ PeerCred) Response {
		var args ExtractPublicArchiveArgs
		if err := json.Unmarshal(req.Args, &args); err != nil {
			return Response{ID: req.ID, OK: false, Error: "invalid args: " + err.Error()}
		}
		if err := ValidateExtractPublicArchiveArgs(args); err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		tree := ipcTree(args.Tree)
		var (
			dest string
			err  error
		)
		if strings.TrimSpace(args.Path) != "" {
			dest, err = ops.ExtractTreeArchiveRel(args.Domain, tree, args.Path, args.Dest, args.Format, args.Skip)
		} else {
			dest, err = ops.ExtractTreeArchive(args.Domain, tree, args.ArchivePath, args.Dest, args.Format, args.Skip)
		}
		if err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		return Response{ID: req.ID, OK: true, Message: fmt.Sprintf("extracted into %s", dest)}
	}
}

func makeTrashTreePaths(ops *helper.Ops) HandlerFunc {
	return func(req Request, _ PeerCred) Response {
		var args TrashTreePathsArgs
		if err := json.Unmarshal(req.Args, &args); err != nil {
			return Response{ID: req.ID, OK: false, Error: "invalid args: " + err.Error()}
		}
		if err := ValidateTrashTreePathsArgs(args); err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		results, err := ops.TrashTreePaths(args.Domain, ipcTree(args.Tree), args.Paths, args.Recursive)
		return jsonResponse(req, results, err)
	}
}

func makeListTrash(ops *helper.Ops) HandlerFunc {
	return func(req Request, _ PeerCred) Response {
		var args ListTrashArgs
		if err := json.Unmarshal(req.Args, &args); err != nil {
			return Response{ID: req.ID, OK: false, Error: "invalid args: " + err.Error()}
		}
		if err := ValidateListTrashArgs(args); err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		items, err := ops.ListTrash(args.Domain)
		return jsonResponse(req, items, err)
	}
}

func makeRestoreTrash(ops *helper.Ops) HandlerFunc {
	return func(req Request, _ PeerCred) Response {
		var args TrashIDsArgs
		if err := json.Unmarshal(req.Args, &args); err != nil {
			return Response{ID: req.ID, OK: false, Error: "invalid args: " + err.Error()}
		}
		if err := ValidateTrashIDsArgs(args); err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		results, err := ops.RestoreTrash(args.Domain, args.IDs)
		return jsonResponse(req, results, err)
	}
}

func makePurgeTrash(ops *helper.Ops) HandlerFunc {
	return func(req Request, _ PeerCred) Response {
		var args TrashIDsArgs
		if err := json.Unmarshal(req.Args, &args); err != nil {
			return Response{ID: req.ID, OK: false, Error: "invalid args: " + err.Error()}
		}
		if err := ValidateTrashIDsArgs(args); err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		results, err := ops.PurgeTrash(args.Domain, args.IDs)
		return jsonResponse(req, results, err)
	}
}

func makeEmptyTrash(ops *helper.Ops) HandlerFunc {
	return func(req Request, _ PeerCred) Response {
		var args ListTrashArgs
		if err := json.Unmarshal(req.Args, &args); err != nil {
			return Response{ID: req.ID, OK: false, Error: "invalid args: " + err.Error()}
		}
		if err := ValidateListTrashArgs(args); err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		n, err := ops.EmptyTrash(args.Domain)
		return jsonResponse(req, map[string]int{"removed": n}, err)
	}
}

func makeExpireTrash(ops *helper.Ops) HandlerFunc {
	return func(req Request, _ PeerCred) Response {
		n, err := ops.ExpireTrash(time.Now())
		return jsonResponse(req, map[string]int{"removed": n}, err)
	}
}

func makeZipTreePaths(ops *helper.Ops) HandlerFunc {
	return func(req Request, _ PeerCred) Response {
		var args ZipTreePathsArgs
		if err := json.Unmarshal(req.Args, &args); err != nil {
			return Response{ID: req.ID, OK: false, Error: "invalid args: " + err.Error()}
		}
		if err := ValidateZipTreePathsArgs(args); err != nil {
			return Response{ID: req.ID, OK: false, Error: err.Error()}
		}
		res, err := ops.ZipTreePaths(args.Domain, ipcTree(args.Tree), args.Dir, args.Names, "")
		return jsonResponse(req, res, err)
	}
}

// jsonResponse wraps a handler result as a JSON Message, or an error response.
func jsonResponse(req Request, v any, err error) Response {
	if err != nil {
		return Response{ID: req.ID, OK: false, Error: err.Error()}
	}
	raw, merr := json.Marshal(v)
	if merr != nil {
		return Response{ID: req.ID, OK: false, Error: merr.Error()}
	}
	return Response{ID: req.ID, OK: true, Message: string(raw)}
}

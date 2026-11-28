package app

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
)

const indexMagic = "FINDOFO\x01"

type indexKind string

const (
	indexRoot  indexKind = "root"
	indexQuery indexKind = "query"
)

type indexRootMetadata struct {
	Path   string `json:"path"`
	Volume string `json:"volume,omitempty"`
}
type indexQueryMetadata struct {
	Query       string    `json:"query,omitempty"`
	Arguments   []string  `json:"arguments"`
	Directory   string    `json:"directory"`
	ConfigFiles []string  `json:"config_files,omitempty"`
	UsedAt      time.Time `json:"used_at"`
}
type indexMetadata struct {
	Kind        indexKind            `json:"kind,omitempty"`
	QueryKey    string               `json:"query_key,omitempty"`
	Origin      indexQueryMetadata   `json:"origin"`
	Version     int                  `json:"version"`
	Application string               `json:"application"`
	Platform    string               `json:"platform"`
	Host        string               `json:"host"`
	CreatedAt   time.Time            `json:"created_at"`
	UpdatedAt   time.Time            `json:"updated_at"`
	Roots       []indexRootMetadata  `json:"roots"`
	Queries     []indexQueryMetadata `json:"queries"`
	Cursor      uint64               `json:"event_cursor"`
	Entries     uint64               `json:"entries"`
	Complete    bool                 `json:"complete"`
	Preview     *indexPreview        `json:"preview,omitempty"`
}

// Indexes written before the mode split contain complete root inventories.
func (meta indexMetadata) kind() indexKind {
	if meta.Kind == "" {
		return indexRoot
	}
	return meta.Kind
}

func readIndexHeader(reader io.Reader) (indexMetadata, error) {
	var meta indexMetadata
	magic := make([]byte, len(indexMagic))
	if _, err := io.ReadFull(reader, magic); err != nil {
		return meta, err
	}
	if string(magic) != indexMagic {
		return meta, fmt.Errorf("invalid .fo signature")
	}
	var length uint32
	if err := binary.Read(reader, binary.LittleEndian, &length); err != nil {
		return meta, err
	}
	if length == 0 || length > 1<<20 {
		return meta, fmt.Errorf("invalid .fo metadata length")
	}
	data := make([]byte, length)
	if _, err := io.ReadFull(reader, data); err != nil {
		return meta, err
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return meta, err
	}
	if meta.Version != 1 || len(meta.Roots) == 0 || meta.Entries > 100_000_000 {
		return meta, fmt.Errorf("unsupported .fo index")
	}
	if meta.kind() != indexRoot && meta.kind() != indexQuery || meta.kind() == indexQuery && meta.QueryKey == "" {
		return meta, fmt.Errorf("invalid .fo index mode")
	}
	seen := map[string]bool{}
	for _, root := range meta.Roots {
		if !filepath.IsAbs(root.Path) || filepath.Clean(root.Path) != root.Path || seen[root.Path] {
			return meta, fmt.Errorf("invalid .fo root %q", root.Path)
		}
		seen[root.Path] = true
	}
	return meta, nil
}

func indexHeader(path string) (indexMetadata, error) {
	file, err := os.Open(path)
	if err != nil {
		return indexMetadata{}, err
	}
	defer file.Close()
	return readIndexHeader(file)
}

type indexEncoder struct {
	writer  io.Writer
	err     error
	scratch [10]byte
}

func (encoder *indexEncoder) u(value uint64) {
	if encoder.err != nil {
		return
	}
	n := binary.PutUvarint(encoder.scratch[:], value)
	_, encoder.err = encoder.writer.Write(encoder.scratch[:n])
}
func (encoder *indexEncoder) i(value int64) { encoder.u(uint64(value<<1) ^ uint64(value>>63)) }
func (encoder *indexEncoder) text(value string) {
	encoder.u(uint64(len(value)))
	if encoder.err == nil {
		_, encoder.err = io.WriteString(encoder.writer, value)
	}
}
func (encoder *indexEncoder) stamp(value time.Time, base int64) {
	if value.IsZero() {
		encoder.u(0)
		return
	}
	encoder.u(1)
	encoder.i(value.Unix() - base)
	encoder.u(uint64(value.Nanosecond()))
}

func countIndexNodes(node *directoryNode) uint64 {
	if node == nil {
		return 0
	}
	count := uint64(1)
	for _, child := range node.children {
		count += countIndexNodes(child)
	}
	return count
}

func writeIndex(ctx context.Context, path string, meta indexMetadata, roots map[string]*directoryNode) (err error) {
	meta.Entries = 0
	for _, root := range meta.Roots {
		meta.Entries += countIndexNodes(roots[root.Path])
	}
	return writeIndexContent(ctx, path, meta, func(encoder *indexEncoder) error {
		for rootID, root := range meta.Roots {
			previous := ""
			var previousInode uint64
			var emit func(string, *directoryNode)
			emit = func(relative string, node *directoryNode) {
				if node == nil || encoder.err != nil {
					return
				}
				if err := ctx.Err(); err != nil {
					encoder.err = err
					return
				}
				prefix := 0
				for prefix < len(previous) && prefix < len(relative) && previous[prefix] == relative[prefix] {
					prefix++
				}
				encoder.u(uint64(rootID))
				encoder.u(uint64(prefix))
				encoder.text(relative[prefix:])
				previous = relative
				encoder.u(uint64(node.info.Mode()))
				encoder.i(node.info.Size())
				device, inode, _ := fileIdentity(node.info)
				encoder.u(device)
				encoder.i(int64(inode - previousInode))
				previousInode = inode
				times := searchFileTimes(node.info)
				for _, stamp := range []time.Time{node.info.ModTime(), times.access, times.change, times.birth} {
					encoder.stamp(stamp, meta.CreatedAt.Unix())
				}
				names := make([]string, 0, len(node.children))
				for name := range node.children {
					names = append(names, name)
				}
				slices.Sort(names)
				for _, name := range names {
					emit(filepath.Join(relative, name), node.children[name])
				}
			}
			emit("", roots[root.Path])
		}
		return encoder.err
	})
}

func writeIndexContent(ctx context.Context, path string, meta indexMetadata, emit func(*indexEncoder) error) error {
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	if len(data) > 1<<20 {
		return fmt.Errorf(".fo metadata exceeds 1 MiB")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-")
	if err != nil {
		return err
	}
	defer func() { file.Close(); os.Remove(file.Name()) }()
	buffer := bufio.NewWriterSize(file, 128*1024)
	if _, err := io.WriteString(buffer, indexMagic); err != nil {
		return err
	}
	if err := binary.Write(buffer, binary.LittleEndian, uint32(len(data))); err != nil {
		return err
	}
	if _, err := buffer.Write(data); err != nil {
		return err
	}
	compressed, err := zstd.NewWriter(buffer, zstd.WithEncoderConcurrency(1), zstd.WithEncoderLevel(zstd.SpeedBetterCompression), zstd.WithEncoderCRC(true), zstd.WithWindowSize(1<<20))
	if err != nil {
		return err
	}
	defer compressed.Close()
	encoder := &indexEncoder{writer: compressed}
	if err := emit(encoder); err != nil {
		return err
	}

	if encoder.err != nil {
		return encoder.err
	}
	if err := compressed.Close(); err != nil {
		return err
	}
	if err := buffer.Flush(); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	if directory, err := os.Open(filepath.Dir(path)); err == nil {
		defer directory.Close()
		return directory.Sync()
	}
	return nil
}

type indexDecoder struct {
	reader *bufio.Reader
	err    error
}

func (decoder *indexDecoder) u() uint64 {
	if decoder.err != nil {
		return 0
	}
	var value uint64
	value, decoder.err = binary.ReadUvarint(decoder.reader)
	return value
}
func (decoder *indexDecoder) i() int64 {
	value := decoder.u()
	return int64(value>>1) ^ -int64(value&1)
}
func (decoder *indexDecoder) text() string {
	length := decoder.u()
	if length > 1<<20 {
		decoder.err = fmt.Errorf("oversized .fo string")
		return ""
	}
	if decoder.err != nil {
		return ""
	}
	data := make([]byte, length)
	_, decoder.err = io.ReadFull(decoder.reader, data)
	return string(data)
}
func (decoder *indexDecoder) stamp(base int64) time.Time {
	if decoder.u() == 0 {
		return time.Time{}
	}
	seconds, nanos := base+decoder.i(), decoder.u()
	if nanos >= 1_000_000_000 {
		decoder.err = fmt.Errorf("invalid .fo timestamp")
	}
	return time.Unix(seconds, int64(nanos))
}

func loadIndex(ctx context.Context, path string) (indexMetadata, map[string]*directoryNode, error) {
	file, err := os.Open(path)
	if err != nil {
		return indexMetadata{}, nil, err
	}
	defer file.Close()
	meta, err := readIndexHeader(file)
	if err != nil {
		return meta, nil, err
	}
	if meta.kind() != indexRoot {
		return meta, nil, fmt.Errorf("query results are not a complete root index")
	}
	compressed, err := zstd.NewReader(file, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(128<<20))
	if err != nil {
		return meta, nil, err
	}
	defer compressed.Close()
	decoder := &indexDecoder{reader: bufio.NewReaderSize(compressed, 128*1024)}
	roots := map[string]*directoryNode{}
	type parentFrame struct {
		path string
		node *directoryNode
	}
	parents := make([][]parentFrame, len(meta.Roots))
	previous := make([]string, len(meta.Roots))
	inodes := make([]uint64, len(meta.Roots))
	for entry := uint64(0); entry < meta.Entries; entry++ {
		if err := ctx.Err(); err != nil {
			return meta, nil, err
		}
		rootID, prefix := decoder.u(), decoder.u()
		suffix := decoder.text()
		if decoder.err != nil {
			break
		}
		if rootID >= uint64(len(meta.Roots)) || prefix > uint64(len(previous[rootID])) {
			return meta, nil, fmt.Errorf("invalid .fo path prefix")
		}
		relative := previous[rootID][:prefix] + suffix
		if relative != "" && (filepath.IsAbs(relative) || filepath.Clean(relative) != relative || relative == ".." || strings.HasPrefix(relative, "../") || strings.ContainsRune(relative, 0)) {
			return meta, nil, fmt.Errorf("invalid .fo relative path")
		}
		previous[rootID] = relative
		root := meta.Roots[rootID].Path
		name := strings.Clone(filepath.Base(relative))
		if relative == "" {
			name = filepath.Base(root)
		}
		info := &indexedFileInfo{name: name, mode: fs.FileMode(decoder.u()), size: decoder.i(), device: decoder.u()}
		inodes[rootID] += uint64(decoder.i())
		info.inode = inodes[rootID]
		info.modified = decoder.stamp(meta.CreatedAt.Unix())
		info.times = searchTimes{access: decoder.stamp(meta.CreatedAt.Unix()), change: decoder.stamp(meta.CreatedAt.Unix()), birth: decoder.stamp(meta.CreatedAt.Unix())}
		if decoder.err != nil {
			break
		}

		node := &directoryNode{info: info}
		if info.IsDir() {
			node.children = map[string]*directoryNode{}
		}
		if relative == "" {
			if roots[root] != nil {
				return meta, nil, fmt.Errorf("duplicate .fo root")
			}
			roots[root] = node
		} else {
			parent := filepath.Dir(relative)
			if parent == "." {
				parent = ""
			}
			stack := parents[rootID]
			for len(stack) > 0 && stack[len(stack)-1].path != parent {
				stack[len(stack)-1].node.summarize()
				stack = stack[:len(stack)-1]
			}
			parents[rootID] = stack
			if len(stack) == 0 {
				return meta, nil, fmt.Errorf("missing .fo parent")
			}
			ancestor := stack[len(stack)-1].node
			if ancestor.children[info.name] != nil {
				return meta, nil, fmt.Errorf("duplicate .fo path")
			}
			ancestor.children[info.name] = node
		}
		if info.IsDir() {
			parents[rootID] = append(parents[rootID], parentFrame{relative, node})
		} else {
			node.summarize()
		}
	}
	if decoder.err != nil {
		return meta, nil, decoder.err
	}
	if _, err := decoder.reader.ReadByte(); err != io.EOF {
		if err == nil {
			err = fmt.Errorf("trailing .fo data")
		}
		return meta, nil, err
	}
	for _, stack := range parents {
		for index := len(stack) - 1; index >= 0; index-- {
			stack[index].node.summarize()
		}
	}
	return meta, roots, nil
}

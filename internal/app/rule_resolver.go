package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Resolvers are ordinary programs. Rules supply argv; findo supplies one JSON
// request on stdin and accepts one JSON response on stdout, without a shell.
type resolverSpec struct {
	Command   []string `json:"command"`
	TimeoutMS int      `json:"timeout_ms,omitempty"`
	base      string
}

func (spec resolverSpec) validate() error {
	if len(spec.Command) == 0 || strings.TrimSpace(spec.Command[0]) == "" {
		return fmt.Errorf("%s", tr("resolver 需要非空 command 参数数组"))
	}
	for _, arg := range spec.Command {
		if strings.ContainsRune(arg, 0) {
			return fmt.Errorf("%s", tr("resolver command 不能包含 NUL"))
		}
	}
	if spec.TimeoutMS < 0 || spec.TimeoutMS > 60000 {
		return fmt.Errorf("%s", tr("resolver timeout_ms 需要在 0 到 60000 之间"))
	}
	return nil
}

func (spec resolverSpec) key() string {
	data, _ := json.Marshal(spec)
	return spec.base + "\x00" + string(data)
}

type resolverEntry struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Type string `json:"type"`
	Size int64  `json:"size"`
}

type resolverRequest struct {
	Values    map[string]string `json:"values,omitempty"`
	Version   int               `json:"version"`
	Operation string            `json:"operation"`
	Home      string            `json:"home"`
	Roots     []string          `json:"roots,omitempty"`
	Entry     *resolverEntry    `json:"entry,omitempty"`
}

type resolverResponse struct {
	Include *bool             `json:"include,omitempty"`
	Paths   []string          `json:"paths,omitempty"`
	Values  map[string]string `json:"values,omitempty"`
}

const resolverOutputLimit = 1024 * 1024

type limitedResolverOutput struct {
	buffer   bytes.Buffer
	exceeded bool
}

func (output *limitedResolverOutput) Write(data []byte) (int, error) {
	if len(data) > resolverOutputLimit-output.buffer.Len() {
		output.exceeded = true
		return 0, fmt.Errorf("%s", tr("resolver 输出超过 1 MiB"))
	}
	return output.buffer.Write(data)
}

var metadataField = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

func (spec resolverSpec) runProgram(ctx context.Context, request any) ([]byte, error) {
	if err := spec.validate(); err != nil {
		return nil, err
	}
	timeout := 3 * time.Second
	if spec.TimeoutMS > 0 {
		timeout = time.Duration(spec.TimeoutMS) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	input, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	command := exec.CommandContext(ctx, spec.Command[0], spec.Command[1:]...)
	command.Dir = spec.base
	command.Stdin = bytes.NewReader(input)
	var stdout, stderr limitedResolverOutput
	command.Stdout, command.Stderr = &stdout, &stderr
	// Also bound inherited output pipes if a resolver leaves a child running.
	command.WaitDelay = 100 * time.Millisecond
	err = command.Run()
	if stdout.exceeded || stderr.exceeded {
		return nil, fmt.Errorf("%s", tr("resolver 输出超过 1 MiB"))
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("resolver %s: %w", spec.Command[0], ctx.Err())
		}
		detail := safeText(strings.TrimSpace(stderr.buffer.String()))
		if len(detail) > 512 {
			detail = detail[:512]
		}
		return nil, fmt.Errorf("resolver %s: %w (%s)", spec.Command[0], err, detail)
	}
	return stdout.buffer.Bytes(), nil
}

func (spec resolverSpec) run(ctx context.Context, request resolverRequest) (resolverResponse, error) {
	var response resolverResponse
	request.Version = 1
	output, err := spec.runProgram(ctx, request)
	if err != nil {
		return response, err
	}
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&response); err != nil {
		return response, fmt.Errorf("resolver JSON: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return response, fmt.Errorf("%s", tr("resolver 必须返回单个 JSON 对象"))
	}
	switch request.Operation {
	case "select":
		if response.Include == nil || response.Paths != nil {
			return response, fmt.Errorf("select resolver requires include and optional values")
		}
		for key := range response.Values {
			if !metadataField.MatchString(key) {
				return response, fmt.Errorf("invalid metadata field %q", key)
			}
		}
	case "roots":
		if response.Paths == nil || len(response.Values) > 0 || response.Include != nil {
			return response, fmt.Errorf("%s", tr("roots resolver 需要返回 paths 数组"))
		}
		for _, path := range response.Paths {
			if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
				return response, fmt.Errorf("%s", tr("resolver paths 需要绝对路径，不能包含 NUL"))
			}
		}
	case "metadata":
		if response.Values == nil || response.Paths != nil || response.Include != nil {
			return response, fmt.Errorf("%s", tr("metadata resolver 需要返回 values 对象"))
		}
		for key := range response.Values {
			if !metadataField.MatchString(key) {
				return response, fmt.Errorf(tr("resolver: 无效 metadata 字段 %q"), key)
			}
		}
	default:
		return response, fmt.Errorf(tr("resolver: 未知 operation %q"), request.Operation)
	}
	return response, nil
}

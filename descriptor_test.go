package protox_test

import (
	"strings"
	"testing"
	"time"

	"github.com/streamingfast/protox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	_ "google.golang.org/protobuf/types/known/timestamppb"
)

func walkField(name, typeName string, label descriptorpb.FieldDescriptorProto_Label, num int32) *descriptorpb.FieldDescriptorProto {
	f := &descriptorpb.FieldDescriptorProto{Name: proto.String(name), Number: proto.Int32(num), Label: label.Enum()}
	if typeName == "" {
		f.Type = descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum()
	} else {
		f.Type = descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum()
		f.TypeName = proto.String(typeName)
	}
	return f
}

func opt(name, typeName string, num int32) *descriptorpb.FieldDescriptorProto {
	return walkField(name, typeName, descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL, num)
}

func rep(name, typeName string, num int32) *descriptorpb.FieldDescriptorProto {
	return walkField(name, typeName, descriptorpb.FieldDescriptorProto_LABEL_REPEATED, num)
}

// Schema (package t):
//
//	Root { string id; Call call; Shared a; Shared b; Timestamp ts; map<string, Entry> entries; }
//	Call { string name; repeated Call calls; Shared s; }
//	Shared { string v; }
//	Entry { string e; }
func walkTestRoot(t *testing.T) protoreflect.MessageDescriptor {
	t.Helper()

	mapEntry := &descriptorpb.DescriptorProto{
		Name:    proto.String("EntriesEntry"),
		Options: &descriptorpb.MessageOptions{MapEntry: proto.Bool(true)},
		Field: []*descriptorpb.FieldDescriptorProto{
			opt("key", "", 1),
			opt("value", ".t.Entry", 2),
		},
	}

	fd := &descriptorpb.FileDescriptorProto{
		Name:       proto.String("t.proto"),
		Package:    proto.String("t"),
		Syntax:     proto.String("proto3"),
		Dependency: []string{"google/protobuf/timestamp.proto"},
		MessageType: []*descriptorpb.DescriptorProto{
			{
				Name: proto.String("Root"),
				Field: []*descriptorpb.FieldDescriptorProto{
					opt("id", "", 1),
					opt("call", ".t.Call", 2),
					opt("a", ".t.Shared", 3),
					opt("b", ".t.Shared", 4),
					opt("ts", ".google.protobuf.Timestamp", 5),
					rep("entries", ".t.Root.EntriesEntry", 6),
				},
				NestedType: []*descriptorpb.DescriptorProto{mapEntry},
			},
			{
				Name: proto.String("Call"),
				Field: []*descriptorpb.FieldDescriptorProto{
					opt("name", "", 1),
					rep("calls", ".t.Call", 2),
					opt("s", ".t.Shared", 3),
				},
			},
			{Name: proto.String("Shared"), Field: []*descriptorpb.FieldDescriptorProto{opt("v", "", 1)}},
			{Name: proto.String("Entry"), Field: []*descriptorpb.FieldDescriptorProto{opt("e", "", 1)}},
		},
	}

	file, err := protodesc.NewFile(fd, protoregistry.GlobalFiles)
	require.NoError(t, err)

	return file.Messages().ByName("Root")
}

func chainNames(chain []protoreflect.FieldDescriptor) string {
	names := make([]string, len(chain))
	for i, f := range chain {
		names[i] = string(f.Name())
	}
	return strings.Join(names, ".")
}

func walkChains(root protoreflect.MessageDescriptor, filter func(protoreflect.FieldDescriptor) bool) []string {
	var out []string
	for w := range protox.WalkMessageFields(root, filter) {
		out = append(out, chainNames(w.Chain))
		if w.Field != w.Chain[len(w.Chain)-1] {
			panic("last chain element must be the field")
		}
	}
	return out
}

func TestWalkMessageFields(t *testing.T) {
	root := walkTestRoot(t)

	assert.Equal(t, []string{
		"id",
		"call",
		"call.name",
		"call.calls", // recursive: yielded, not descended
		"call.s",
		"call.s.v",
		"a",
		"a.v",
		"b", // Shared reached by several paths: walked once per path
		"b.v",
		"ts", // well-known: yielded, not descended
		"entries",
		"entries.key",
		"entries.value",
		"entries.value.e",
	}, walkChains(root, nil))
}

func TestWalkMessageFields_filter(t *testing.T) {
	root := walkTestRoot(t)

	got := walkChains(root, func(f protoreflect.FieldDescriptor) bool { return f.Name() == "call" || f.Name() == "ts" })
	assert.NotContains(t, got, "call")
	assert.NotContains(t, got, "call.name")
	assert.NotContains(t, got, "ts")
	assert.Contains(t, got, "a.v")
}

func TestWalkMessageFields_earlyBreak(t *testing.T) {
	root := walkTestRoot(t)

	count := 0
	for range protox.WalkMessageFields(root, nil) {
		count++
		if count == 3 {
			break
		}
	}
	assert.Equal(t, 3, count)

	// Break while deep in a nested message
	count = 0
	for w := range protox.WalkMessageFields(root, nil) {
		count++
		if chainNames(w.Chain) == "call.s.v" {
			break
		}
	}
	assert.Equal(t, 6, count)
}

func TestWalkedField_ChainClone(t *testing.T) {
	root := walkTestRoot(t)

	var got []string
	var kept [][]protoreflect.FieldDescriptor
	for w := range protox.WalkMessageFields(root, nil) {
		kept = append(kept, w.ChainClone())
	}
	for _, c := range kept {
		got = append(got, chainNames(c))
	}
	assert.Equal(t, walkChains(root, nil), got)
}

func TestWalkMessageFields_recursiveTerminates(t *testing.T) {
	root := walkTestRoot(t)

	done := make(chan []string)
	go func() {
		var names []string
		for w := range protox.WalkMessageFields(root, nil) {
			names = append(names, string(w.Field.FullName()))
		}
		done <- names
	}()

	select {
	case names := <-done:
		assert.Contains(t, names, "t.Call.calls")
		assert.Equal(t, 1, countOf(names, "t.Call.name"))
		// Shared reached via call.s, a and b
		assert.Equal(t, 3, countOf(names, "t.Shared.v"))
	case <-time.After(5 * time.Second):
		require.Fail(t, "WalkMessageFields did not terminate on recursive type")
	}
}

func countOf(s []string, v string) (n int) {
	for _, x := range s {
		if x == v {
			n++
		}
	}
	return
}

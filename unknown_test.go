package protox_test

import (
	"fmt"
	"testing"

	"github.com/streamingfast/protox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
)

func TestWalkUnknownFields_none(t *testing.T) {
	root, _ := unknownTestMessages(t)
	assert.Empty(t, collectUnknown(root))
}

func TestWalkUnknownFields_nilAndInvalid(t *testing.T) {
	assert.Empty(t, collectUnknown(nil))

	root, _ := unknownTestMessages(t)
	var invalid protoreflect.Message = root.Get(root.Descriptor().Fields().ByName("child")).Message()
	require.False(t, invalid.IsValid())
	assert.Empty(t, collectUnknown(invalid))
}

func TestWalkUnknownFields_topLevel(t *testing.T) {
	root, _ := unknownTestMessages(t)
	root.SetUnknown(unknownBytes(100))

	assert.Equal(t, []string{"test.Root:100"}, collectUnknown(root))
}

func TestWalkUnknownFields_severalNumbersAndRepeats(t *testing.T) {
	root, _ := unknownTestMessages(t)
	root.SetUnknown(unknownBytes(100, 101, 100, 102, 101))

	assert.Equal(t, []string{"test.Root:100", "test.Root:101", "test.Root:102"}, collectUnknown(root))
}

func TestWalkUnknownFields_nested(t *testing.T) {
	root, newChild := unknownTestMessages(t)
	child := newChild()
	child.SetUnknown(unknownBytes(200))
	root.Set(root.Descriptor().Fields().ByName("child"), protoreflect.ValueOfMessage(child))

	assert.Equal(t, []string{"test.Child:200"}, collectUnknown(root))
}

func TestWalkUnknownFields_list(t *testing.T) {
	root, newChild := unknownTestMessages(t)
	list := root.Mutable(root.Descriptor().Fields().ByName("items")).List()
	for _, n := range []protowire.Number{300, 301} {
		c := newChild()
		c.SetUnknown(unknownBytes(n))
		list.Append(protoreflect.ValueOfMessage(c))
	}

	assert.Equal(t, []string{"test.Child:300", "test.Child:301"}, collectUnknown(root))
}

func TestWalkUnknownFields_map(t *testing.T) {
	root, newChild := unknownTestMessages(t)
	m := root.Mutable(root.Descriptor().Fields().ByName("by_name")).Map()
	c := newChild()
	c.SetUnknown(unknownBytes(400))
	m.Set(protoreflect.ValueOfString("a").MapKey(), protoreflect.ValueOfMessage(c))

	assert.Equal(t, []string{"test.Child:400"}, collectUnknown(root))
}

func TestWalkUnknownFields_earlyBreak(t *testing.T) {
	root, newChild := unknownTestMessages(t)
	root.SetUnknown(unknownBytes(100, 101))
	list := root.Mutable(root.Descriptor().Fields().ByName("items")).List()
	for _, n := range []protowire.Number{300, 301} {
		c := newChild()
		c.SetUnknown(unknownBytes(n))
		list.Append(protoreflect.ValueOfMessage(c))
	}

	// Break on the first yielded value.
	count := 0
	for range protox.WalkUnknownFields(root) {
		count++
		break
	}
	assert.Equal(t, 1, count)

	// Break while inside the recursion.
	var got []string
	for msg, n := range protox.WalkUnknownFields(root) {
		got = append(got, unknownKey(msg, n))
		if n == 300 {
			break
		}
	}
	assert.Equal(t, []string{"test.Root:100", "test.Root:101", "test.Child:300"}, got)
}

func collectUnknown(msg protoreflect.Message) (out []string) {
	for m, n := range protox.WalkUnknownFields(msg) {
		out = append(out, unknownKey(m, n))
	}
	return out
}

func unknownKey(m protoreflect.Message, n protowire.Number) string {
	return fmt.Sprintf("%s:%d", m.Descriptor().FullName(), n)
}

func unknownBytes(numbers ...protowire.Number) []byte {
	var b []byte
	for _, n := range numbers {
		b = protowire.AppendTag(b, n, protowire.VarintType)
		b = protowire.AppendVarint(b, 1)
	}
	return b
}

// unknownTestMessages returns an empty test.Root message and a constructor of test.Child.
//
//	message Child { string name = 1; }
//	message Root { Child child = 1; repeated Child items = 2; map<string, Child> by_name = 3; }
func unknownTestMessages(t *testing.T) (protoreflect.Message, func() protoreflect.Message) {
	t.Helper()

	opt := descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum()
	rep := descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum()
	msgType := descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum()
	strType := descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum()

	files, err := protodesc.NewFiles(&descriptorpb.FileDescriptorSet{
		File: []*descriptorpb.FileDescriptorProto{{
			Name:    proto.String("unknown_test.proto"),
			Package: proto.String("test"),
			Syntax:  proto.String("proto3"),
			MessageType: []*descriptorpb.DescriptorProto{
				{
					Name:  proto.String("Child"),
					Field: []*descriptorpb.FieldDescriptorProto{{Name: proto.String("name"), JsonName: proto.String("name"), Number: proto.Int32(1), Label: opt, Type: strType}},
				},
				{
					Name: proto.String("Root"),
					Field: []*descriptorpb.FieldDescriptorProto{
						{Name: proto.String("child"), JsonName: proto.String("child"), Number: proto.Int32(1), Label: opt, Type: msgType, TypeName: proto.String(".test.Child")},
						{Name: proto.String("items"), JsonName: proto.String("items"), Number: proto.Int32(2), Label: rep, Type: msgType, TypeName: proto.String(".test.Child")},
						{Name: proto.String("by_name"), JsonName: proto.String("byName"), Number: proto.Int32(3), Label: rep, Type: msgType, TypeName: proto.String(".test.Root.ByNameEntry")},
					},
					NestedType: []*descriptorpb.DescriptorProto{{
						Name:    proto.String("ByNameEntry"),
						Options: &descriptorpb.MessageOptions{MapEntry: proto.Bool(true)},
						Field: []*descriptorpb.FieldDescriptorProto{
							{Name: proto.String("key"), JsonName: proto.String("key"), Number: proto.Int32(1), Label: opt, Type: strType},
							{Name: proto.String("value"), JsonName: proto.String("value"), Number: proto.Int32(2), Label: opt, Type: msgType, TypeName: proto.String(".test.Child")},
						},
					}},
				},
			},
		}},
	})
	require.NoError(t, err)

	rootDesc, err := files.FindDescriptorByName("test.Root")
	require.NoError(t, err)
	childDesc, err := files.FindDescriptorByName("test.Child")
	require.NoError(t, err)

	return dynamicpb.NewMessage(rootDesc.(protoreflect.MessageDescriptor)).ProtoReflect(),
		func() protoreflect.Message {
			return dynamicpb.NewMessage(childDesc.(protoreflect.MessageDescriptor))
		}
}

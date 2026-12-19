package protox

import (
	"errors"
	"fmt"
	"iter"
	"slices"

	"github.com/streamingfast/logging"
	"go.uber.org/zap"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
)

// FindMessageByNameInFiles finds a message descriptor by name in a list of file descriptors. It returns nil if the
// message is not found.
//
// An error is returned if the file descriptors cannot be used to create a new proto files set or an unknown error
// occurred while finding the descriptor by name.
func FindMessageByNameInFiles(files []*descriptorpb.FileDescriptorProto, name protoreflect.FullName) (protoreflect.MessageDescriptor, error) {
	protoSet := &descriptorpb.FileDescriptorSet{
		File: files,
	}

	protoFiles, err := protodesc.NewFiles(protoSet)
	if err != nil {
		return nil, fmt.Errorf("new proto files: %w", err)
	}

	descriptor, err := protoFiles.FindDescriptorByName(name)
	if err != nil {
		if errors.Is(err, protoregistry.NotFound) {
			return nil, nil
		}

		return nil, fmt.Errorf("find descriptor by name: %w", err)
	}

	if v, ok := descriptor.(protoreflect.MessageDescriptor); ok {
		return v, nil
	}

	return nil, nil
}

// FindMessageRepeatedFields returns all fields (shallow traversal, so first level fields) that are
// a repeated field, e.g. that [protoreflect.FieldDescriptor] `IsList` is true).
func FindMessageRepeatedFields(descriptor protoreflect.MessageDescriptor) (out []protoreflect.FieldDescriptor) {
	fields := descriptor.Fields()
	for i := range fields.Len() {
		field := fields.Get(i)
		if field.IsList() {
			out = append(out, field)
		}
	}

	return
}

// FindMessageFirstRepeatedField returns the first field (shallow traversal, so first level fields) that is
// a repeated field, e.g. that [protoreflect.FieldDescriptor] `IsList` is true).
func FindMessageFirstRepeatedField(descriptor protoreflect.MessageDescriptor) protoreflect.FieldDescriptor {
	fields := descriptor.Fields()
	for i := range fields.Len() {
		field := fields.Get(i)
		if field.IsList() {
			return field
		}
	}

	return nil
}

// MessageRepeatedFieldCount returns the number of repeated fields in the given message descriptor (shallow traversal).
func MessageRepeatedFieldCount(descriptor protoreflect.MessageDescriptor) (count int) {
	fields := descriptor.Fields()
	for i := range fields.Len() {
		if fields.Get(i).IsList() {
			count++
		}
	}

	return
}

// MessageRepeatedFieldNames returns the names of all repeated fields in the given message descriptor (shallow traversal).
func MessageRepeatedFieldNames(descriptor protoreflect.MessageDescriptor) (fieldNames []string) {
	fields := descriptor.Fields()
	for i := range fields.Len() {
		field := fields.Get(i)
		if field.IsList() {
			fieldNames = append(fieldNames, string(field.Name()))
		}
	}

	return
}

// WalkMessageDescriptors walks the message descriptors tree starting from the root message descriptor. It calls the
// `onChild` function for each child message descriptor.
//
// The function stops recursion if the same node is visited more than once.
//
// It follows the fields message recursively and also the repeated fields that are messages.
func WalkMessageDescriptors(root protoreflect.MessageDescriptor, logger *zap.Logger, tracer logging.Tracer, onMessageDescriptor func(messageDescriptor protoreflect.MessageDescriptor)) {
	seenNodes := make(map[protoreflect.FullName]bool)

	var inner func(node protoreflect.MessageDescriptor)
	inner = func(node protoreflect.MessageDescriptor) {
		if exists := seenNodes[node.FullName()]; exists {
			logger.Debug("already visited message descriptor", zap.String("message", string(node.FullName())))
			return
		}

		seenNodes[node.FullName()] = true
		if tracer.Enabled() {
			logger.Debug("walking message descriptor", zap.String("message", string(node.FullName())))
		}

		fields := node.Fields()
		for i := range fields.Len() {
			field := fields.Get(i)

			if tracer.Enabled() {
				logger.Debug("message field descriptor",
					zap.String("field", string(field.FullName())),
					zap.Stringer("kind", field.Kind()),
					zap.Bool("is_list", field.IsList()),
				)
			}

			if field.Kind() != protoreflect.MessageKind && !field.IsList() {
				continue
			}

			message := field.Message()
			if message == nil {
				// This can happen if field is `repeated string` (or any primitive), `Message()` returns `nil` in those cases
				continue
			}

			onMessageDescriptor(message)
			inner(message)
		}
	}

	// The root itself must be visited as it might have a table extension making it a table
	onMessageDescriptor(root)
	inner(root)
}

// WalkedField is an item yielded by [WalkMessageFields]. It is a struct so that more data can be
// added later without breaking callers.
type WalkedField struct {
	// Field is the field currently visited.
	Field protoreflect.FieldDescriptor

	// Chain is the full chain of fields from the root message to [WalkedField.Field], root-level field
	// first and [WalkedField.Field] itself last.
	//
	// WARNING: the underlying slice is reused by the walker between yields, it is only valid until the
	// iterator advances. Use [WalkedField.ChainClone] (or [slices.Clone]) to keep it.
	Chain []protoreflect.FieldDescriptor
}

// ChainClone returns a copy of [WalkedField.Chain] that is safe to retain after the iterator advances.
func (w WalkedField) ChainClone() []protoreflect.FieldDescriptor {
	return slices.Clone(w.Chain)
}

// WalkMessageFields walks all fields of a message descriptor depth-first, yielding each field along with
// the chain of fields leading to it from the root (see [WalkedField]).
//
// Traversal contract:
//   - A message field is descended into (map fields descend into their entry message like any message field).
//   - A field whose message is already on the current path (root included) is yielded but not descended into,
//     which cuts recursive types.
//   - A field whose message is a well-known `google.protobuf.*` type is yielded but not descended into.
//   - A type reachable through several non-cyclic paths is walked once per path.
//   - A field for which fieldFilter returns true is skipped and not descended into (fieldFilter can be nil).
func WalkMessageFields(root protoreflect.MessageDescriptor, fieldFilter func(protoreflect.FieldDescriptor) bool) iter.Seq[WalkedField] {
	return func(yield func(WalkedField) bool) {
		onPath := map[protoreflect.FullName]struct{}{root.FullName(): {}}
		var chain []protoreflect.FieldDescriptor

		var walk func(desc protoreflect.MessageDescriptor) bool
		walk = func(desc protoreflect.MessageDescriptor) bool {
			fields := desc.Fields()
			for i := range fields.Len() {
				field := fields.Get(i)
				if fieldFilter != nil && fieldFilter(field) {
					continue
				}

				chain = append(chain, field)
				if !yield(WalkedField{Field: field, Chain: chain}) {
					return false
				}

				if field.Kind() == protoreflect.MessageKind && !IsWellKnownGoogleField(field) {
					msg := field.Message()
					if _, cyclic := onPath[msg.FullName()]; !cyclic {
						onPath[msg.FullName()] = struct{}{}
						ok := walk(msg)
						delete(onPath, msg.FullName())
						if !ok {
							return false
						}
					}
				}

				chain = chain[:len(chain)-1]
			}
			return true
		}

		walk(root)
	}
}

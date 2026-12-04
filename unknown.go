package protox

import (
	"iter"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// WalkUnknownFields walks msg recursively and yields (message, field number) for every
// unknown field found in the tree, including inside populated message fields, list
// elements and map values.
//
// A message holding unknown bytes yields each distinct unknown field number once, in
// order of first appearance, even when that number occurs several times in the bytes.
// Unknown bytes that cannot be parsed stop the scan of that message; numbers parsed
// before the malformed bytes are still yielded. A message's own unknown fields are
// yielded before those of its sub-messages.
//
// A nil or invalid message yields nothing. Iteration stops as soon as the consumer
// stops, including from inside the recursion.
func WalkUnknownFields(msg protoreflect.Message) iter.Seq2[protoreflect.Message, protowire.Number] {
	return func(yield func(protoreflect.Message, protowire.Number) bool) {
		walkUnknownFields(msg, yield)
	}
}

func walkUnknownFields(msg protoreflect.Message, yield func(protoreflect.Message, protowire.Number) bool) bool {
	if msg == nil || !msg.IsValid() {
		return true
	}

	var seen map[protowire.Number]struct{}
	unknown := msg.GetUnknown()
	for len(unknown) > 0 {
		number, _, n := protowire.ConsumeField(unknown)
		if n < 0 {
			break
		}
		unknown = unknown[n:]

		if _, ok := seen[number]; ok {
			continue
		}
		if seen == nil {
			seen = map[protowire.Number]struct{}{}
		}
		seen[number] = struct{}{}

		if !yield(msg, number) {
			return false
		}
	}

	cont := true
	msg.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case fd.IsList() && fd.Message() != nil:
			list := v.List()
			for i := range list.Len() {
				if cont = walkUnknownFields(list.Get(i).Message(), yield); !cont {
					break
				}
			}
		case fd.IsMap() && fd.MapValue().Message() != nil:
			v.Map().Range(func(_ protoreflect.MapKey, mv protoreflect.Value) bool {
				cont = walkUnknownFields(mv.Message(), yield)
				return cont
			})
		case fd.Message() != nil && !fd.IsList() && !fd.IsMap():
			cont = walkUnknownFields(v.Message(), yield)
		}
		return cont
	})

	return cont
}

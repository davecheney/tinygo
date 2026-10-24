package interp

// This file implements memory as used by interp in a reversible way.
// Each new function call creates a new layer which is merged in the parent on
// successful return and is thrown away when the function couldn't complete (in
// which case the function call is done at runtime).
// Memory is not typed, except that there is a difference between pointer and
// non-pointer data. A pointer always points to an object. This implies:
//   * Nil pointers are zero, and are not considered a pointer.
//   * Pointers for memory-mapped I/O point to numeric pointer values, and are
//     thus not considered pointers but regular values. Dereferencing them cannot be
//     done in interp and results in a revert.
//
// Right now the memory is assumed to be little endian. This will need an update
// for big endian architectures, if TinyGo ever adds support for one.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/tinygo-org/tinygo/internal/llvmutil"
	"tinygo.org/x/go-llvm"
)

// An object is a memory buffer that may be an already existing global or a
// global created with runtime.alloc or the alloca instruction. If llvmGlobal is
// set, that's the global for this object, otherwise it needs to be created (if
// it is still reachable when the package initializer returns). The
// llvmLayoutType is not necessarily a complete type: it may need to be
// repeated (for example, for a slice value).
//
// Objects are copied in a memory view when they are stored to, to provide the
// ability to roll back interpreting a function.
type object struct {
	llvmGlobal     llvm.Value
	llvmType       llvm.Type // must match llvmGlobal.GlobalValueType() if both are set, may be unset if llvmGlobal is set
	llvmLayoutType llvm.Type // LLVM type based on runtime.alloc layout parameter, if available
	globalName     string    // name, if not yet created (not guaranteed to be the final name)
	buffer         value     // buffer with value as given by interp, nil if external
	size           uint32    // must match buffer.len(), if available
	align          int       // alignment of the object (may be 0 if unknown)
	constant       bool      // true if this is a constant global
	noStore        bool      // true if the linker may keep a different definition
	marked         uint8     // 0 means unmarked, 1 means external read, 2 means external write
}

// clone() returns a cloned version of this object, for when an object needs to
// be written to for example.
func (obj object) clone() object {
	if obj.buffer != nil {
		obj.buffer = obj.buffer.clone()
	}
	return obj
}

// A memoryView is bound to a function activation. Loads are done from this view
// or a parent view (up to the *runner if it isn't included in a view). Stores
// copy the object to the current view.
//
// For details, see the README in the package.
type memoryView struct {
	r          *runner
	parent     *memoryView
	objects    map[uint32]object
	attributes llvmutil.FunctionUsageAttributes

	// These instructions were added to runtime.initAll while interpreting a
	// function. They are stored here in a list so they can be removed if the
	// execution of the function needs to be rolled back.
	instructions []llvm.Value
}

// extend integrates the changes done by the sub-memoryView into this memory
// view. This happens when a function is successfully interpreted and returns to
// the parent, in which case all changed objects should be included in this
// memory view.
func (mv *memoryView) extend(sub memoryView) {
	if len(sub.objects) > len(mv.objects) {
		// Keep the larger map. Objects in sub are newer than those in mv.
		for index, obj := range mv.objects {
			if _, ok := sub.objects[index]; !ok {
				sub.objects[index] = obj
			}
		}
		mv.objects = sub.objects
	} else {
		maps.Copy(mv.objects, sub.objects)
	}
	mv.instructions = append(mv.instructions, sub.instructions...)
	mv.attributes = mv.attributes.Merge(sub.attributes)
}

// revert undoes changes done in this memory view: it removes all instructions
// created in this memoryView. Do not reuse this memoryView.
func (mv *memoryView) revert() {
	// Erase instructions in reverse order.
	for _, llvmInst := range slices.Backward(mv.instructions) {

		if llvmInst.IsAInstruction().IsNil() {
			// The IR builder will try to create constant versions of
			// instructions whenever possible. If it does this, it's not an
			// instruction and thus shouldn't be removed.
			continue
		}
		llvmInst.EraseFromParentAsInstruction()
	}
}

// markExternalLoad marks the given LLVM value as having an external read. That
// means that the interpreter can still read from it, but cannot write to it as
// that would mean the external read (done at runtime) reads from a state that
// would not exist had the whole initialization been done at runtime.
func (mv *memoryView) markExternalLoad(llvmValue llvm.Value) error {
	return mv.markExternal(llvmValue, 1)
}

// markExternalStore marks the given LLVM value as having an external write.
// This means that the interpreter can no longer read from it or write to it, as
// that would happen in a different order than if all initialization were
// happening at runtime.
func (mv *memoryView) markExternalStore(llvmValue llvm.Value) error {
	return mv.markExternal(llvmValue, 2)
}

// markExternal is a helper for markExternalLoad and markExternalStore, and
// should not be called directly.
func (mv *memoryView) markExternal(llvmValue llvm.Value, mark uint8) error {
	if llvmValue.IsUndef() || llvmValue.IsNull() {
		// Null and undef definitely don't contain (valid) pointers.
		return nil
	}
	if !llvmValue.IsAInstruction().IsNil() || !llvmValue.IsAArgument().IsNil() {
		// These are considered external by default, there is nothing to mark.
		return nil
	}

	if !llvmValue.IsAGlobalValue().IsNil() {
		objectIndex := mv.r.getValue(llvmValue).(pointerValue).index()
		obj := mv.get(objectIndex)
		if obj.marked < mark {
			obj = obj.clone()
			obj.marked = mark
			if mv.objects == nil {
				mv.objects = make(map[uint32]object)
			}
			mv.objects[objectIndex] = obj
			if !llvmValue.IsAGlobalVariable().IsNil() {
				// Using mark '2' (which means read/write access) because
				// even from an object that is only read from, the resulting
				// loaded pointer can be written to.
				if obj.buffer != nil {
					// The LLVM initializer is only updated after interp has
					// finished, so walk the current value of the object.
					err := mv.markExternalPointers(obj.buffer)
					if err != nil {
						return err
					}
				} else if initializer := llvmValue.Initializer(); !initializer.IsNil() {
					err := mv.markExternal(initializer, 2)
					if err != nil {
						return err
					}
				}
			} else {
				// This is a function. Go through all instructions and mark all
				// objects in there.
				for bb := range llvmutil.BasicBlocks(llvmValue) {
					for inst := range llvmutil.Instructions(bb) {
						opcode := inst.InstructionOpcode()
						if opcode == llvm.Call {
							calledValue := inst.CalledValue()
							if !calledValue.IsAFunction().IsNil() {
								functionName := calledValue.Name()
								if strings.HasPrefix(functionName, "llvm.dbg.") || functionName == "llvm.assume" || strings.HasPrefix(functionName, "llvm.lifetime.") {
									continue
								}
							}
						}
						if isBranch(inst) || opcode == llvm.Switch {
							// These don't affect memory. Skipped here because
							// they also have a label as operand.
							continue
						}
						numOperands := inst.OperandsCount()
						for i := range numOperands {
							// Using mark '2' (which means read/write access)
							// because this might be a store instruction.
							err := mv.markExternal(inst.Operand(i), 2)
							if err != nil {
								return err
							}
						}
					}
				}
			}
		}
	} else if !llvmValue.IsAConstantExpr().IsNil() {
		switch llvmValue.Opcode() {
		case llvm.IntToPtr, llvm.PtrToInt, llvm.BitCast, llvm.GetElementPtr:
			err := mv.markExternal(llvmValue.Operand(0), mark)
			if err != nil {
				return err
			}
		case llvm.Add, llvm.Sub, llvm.Mul, llvm.UDiv, llvm.SDiv, llvm.URem, llvm.SRem, llvm.Shl, llvm.LShr, llvm.AShr, llvm.And, llvm.Or, llvm.Xor:
			// Integer binary operators. Mark both operands.
			err := mv.markExternal(llvmValue.Operand(0), mark)
			if err != nil {
				return err
			}
			err = mv.markExternal(llvmValue.Operand(1), mark)
			if err != nil {
				return err
			}
		default:
			return fmt.Errorf("interp: unknown constant expression '%s'", instructionNameMap[llvmValue.Opcode()])
		}
	} else if !llvmValue.IsAInlineAsm().IsNil() {
		// Inline assembly can modify globals but only exported globals. Let's
		// hope the author knows what they're doing.
	} else {
		llvmType := llvmValue.Type()
		switch llvmType.TypeKind() {
		case llvm.IntegerTypeKind, llvm.FloatTypeKind, llvm.DoubleTypeKind:
			// Nothing to do here. Integers and floats aren't pointers so don't
			// need any marking.
		case llvm.StructTypeKind:
			numElements := llvmType.StructElementTypesCount()
			for i := range numElements {
				element := llvmValue.AggregateElement(i)
				err := mv.markExternal(element, mark)
				if err != nil {
					return err
				}
			}
		case llvm.ArrayTypeKind:
			if llvmValue.IsAConstantDataSequential() {
				// Constant data arrays hold only integers or floats.
				return nil
			}
			numElements := llvmType.ArrayLength()
			for i := range numElements {
				element := llvmValue.AggregateElement(i)
				err := mv.markExternal(element, mark)
				if err != nil {
					return err
				}
			}
		default:
			return errors.New("interp: unknown type kind in markExternalValue")
		}
	}
	return nil
}

// markExternalPointers marks every object that the given value points to as
// having an external load and store.
func (mv *memoryView) markExternalPointers(v value) error {
	raw := v.asRawValue(mv.r)
	for i := range raw.len(mv.r) {
		if !raw.isPointer(i) {
			continue
		}
		err := mv.markExternalObject(pointerValue{raw.slot(i)}.index())
		if err != nil {
			return err
		}
	}
	return nil
}

// markExternalObject marks the object with the given index, and the objects it
// points to, as having an external load and store.
func (mv *memoryView) markExternalObject(index uint32) error {
	obj := mv.get(index)
	if !obj.llvmGlobal.IsNil() {
		return mv.markExternal(obj.llvmGlobal, 2)
	}
	if obj.marked >= 2 {
		return nil
	}
	// This is a heap object that does not have an LLVM global yet.
	obj = obj.clone()
	obj.marked = 2
	if mv.objects == nil {
		mv.objects = make(map[uint32]object)
	}
	mv.objects[index] = obj
	if obj.buffer == nil {
		return nil
	}
	return mv.markExternalPointers(obj.buffer)
}

// hasExternalLoadOrStore returns true if this object has an external load or
// store. If this has happened, it is not possible for the interpreter to load
// from the object or store to it without affecting the behavior of the program.
func (mv *memoryView) hasExternalLoadOrStore(v pointerValue) bool {
	obj := mv.get(v.index())
	return obj.marked >= 1 || obj.noStore
}

// hasExternalStore returns true if this object has an external store. If this
// is true, stores to this object are no longer allowed by the interpreter.
// It returns false if it only has an external load, in which case it is still
// possible for the interpreter to read from the object.
func (mv *memoryView) hasExternalStore(v pointerValue) bool {
	obj := mv.get(v.index())
	return obj.marked >= 2 && !obj.constant
}

// pointersFit returns false if buf, written at p, puts a pointer where the LLVM
// global has no pointer or uintptr element. The initializer cannot hold it.
func (mv *memoryView) pointersFit(p pointerValue, v rawValue) bool {
	global := mv.get(p.index()).llvmGlobal
	if global.IsNil() {
		return true
	}
	ptrSize := mv.r.pointerSize
	n := v.len(mv.r)
	for i := uint32(0); i < n; i++ {
		if !v.isPointer(i) {
			continue
		}
		if i+ptrSize > n || !v.slice(i, i+ptrSize).isWholePointer(mv.r) {
			return false
		}
		if !mv.r.isPointerElement(global.GlobalValueType(), uint64(p.offset())+uint64(i)) {
			return false
		}
		i += ptrSize - 1
	}
	return true
}

// isPointerElement returns true if a pointer or a pointer-sized integer starts
// at offset in t.
func (r *runner) isPointerElement(t llvm.Type, offset uint64) bool {
	for {
		switch t.TypeKind() {
		case llvm.PointerTypeKind:
			return offset == 0
		case llvm.IntegerTypeKind:
			return offset == 0 && t.IntTypeWidth() == int(r.pointerSize)*8
		case llvm.ArrayTypeKind:
			elementSize := r.targetData.TypeAllocSize(t.ElementType())
			if elementSize == 0 || offset/elementSize >= uint64(t.ArrayLength()) {
				return false
			}
			offset %= elementSize
			t = t.ElementType()
		case llvm.StructTypeKind:
			i := t.StructElementTypesCount() - 1
			for i >= 0 && r.targetData.ElementOffset(t, i) > offset {
				i--
			}
			if i < 0 {
				return false
			}
			offset -= r.targetData.ElementOffset(t, i)
			t = t.StructElementTypes()[i]
		default:
			return false
		}
	}
}

// get returns an object that can only be read from, as it may return an object
// of a parent view.
func (mv *memoryView) get(index uint32) object {
	if obj, ok := mv.objects[index]; ok {
		return obj
	}
	if mv.parent != nil {
		return mv.parent.get(index)
	}
	return mv.r.objects[index]
}

// getWritable returns an object that can be written to.
func (mv *memoryView) getWritable(index uint32) object {
	if obj, ok := mv.objects[index]; ok {
		// Object is already in the current memory view, so can be modified.
		return obj
	}
	// Object is not currently in this view. Get it, and clone it for use.
	obj := mv.get(index).clone()
	if mv.objects == nil {
		mv.objects = make(map[uint32]object)
	}
	mv.objects[index] = obj
	return obj
}

// Replace the object (indicated with index) with the given object. This put is
// only done at the current memory view, so that if this memory view is reverted
// the object is not changed.
func (mv *memoryView) put(index uint32, obj object) {
	if mv.objects == nil {
		mv.objects = make(map[uint32]object)
	}
	if checks && mv.get(index).buffer == nil {
		panic("writing to external object")
	}
	if checks && mv.get(index).buffer.len(mv.r) != obj.buffer.len(mv.r) {
		panic("put() with a differently-sized object")
	}
	if checks && obj.constant {
		panic("interp: store to a constant")
	}
	mv.objects[index] = obj
}

// Load the value behind the given pointer. Returns nil if the pointer points to
// an external global or if the load is out of bounds of the object (in which
// case the caller defers the load to runtime).
func (mv *memoryView) load(p pointerValue, size uint32) value {
	if checks && mv.hasExternalStore(p) {
		panic("interp: load from object with external store")
	}
	obj := mv.get(p.index())
	if obj.buffer == nil {
		// External global, return nil.
		return nil
	}
	if p.offset() == 0 && size == obj.size {
		return obj.buffer.clone()
	}
	if p.offset()+size > obj.size {
		// The load is out of bounds of the object. This can happen for valid
		// Go programs, for example when dereferencing the pointer returned by
		// unsafe.SliceData on a zero-capacity slice (which points to a
		// zero-sized object). Return nil so the caller defers this load to
		// runtime instead of crashing the compiler.
		return nil
	}
	loaded := obj.buffer.asRawValue(mv.r).slice(p.offset(), p.offset()+size)
	if mv.owned(p.index()) {
		// A store in an owning view may change the buffer in place, so copy
		// the slice to keep the loaded value independent of it.
		return loaded.cloneRaw()
	}
	return loaded
}

// owned reports whether this view or a parent view holds the object, so that a
// store in that view may change its buffer in place.
func (mv *memoryView) owned(index uint32) bool {
	for v := mv; v != nil; v = v.parent {
		if _, ok := v.objects[index]; ok {
			return true
		}
	}
	return false
}

// Store to the value behind the given pointer. This overwrites the value in the
// memory view, so that the changed value is discarded when the memory view is
// reverted. Returns true on success, false if the object to store to is
// external.
func (mv *memoryView) store(v value, p pointerValue) bool {
	if checks && mv.hasExternalLoadOrStore(p) {
		panic("interp: store to object with external load/store")
	}
	index := p.index()
	var obj object
	writable := false
	if mv.objects != nil {
		obj, writable = mv.objects[index]
	}
	if !writable {
		obj = mv.get(index)
	}
	if obj.buffer == nil {
		// External global, return false (for a failure).
		return false
	}
	valueLen := v.len(mv.r)
	if checks && p.offset()+valueLen > obj.size {
		panic("interp: store out of bounds")
	}
	if _, ok := v.(literalValue); !ok && !mv.pointersFit(p, v.asRawValue(mv.r)) {
		// The global type cannot hold this pointer. Store it at runtime.
		return false
	}
	if p.offset() == 0 && valueLen == obj.buffer.len(mv.r) {
		obj.buffer = v.clone()
	} else {
		if !writable {
			obj = obj.clone()
		}
		buffer := obj.buffer.asRawValue(mv.r)
		obj.buffer = buffer
		buffer.slice(p.offset(), p.offset()+valueLen).copyFrom(v.asRawValue(mv.r))
	}
	mv.put(index, obj)
	return true // success
}

// value is some sort of value, comparable to a LLVM constant. It can be
// implemented in various ways for efficiency, but the fallback value (that all
// implementations can be converted to except for localValue) is rawValue.
type value interface {
	// len returns the length in bytes.
	len(r *runner) uint32
	clone() value
	asPointer(*runner) (pointerValue, error)
	asRawValue(*runner) rawValue
	Uint(*runner) (uint64, error)
	Int(*runner) (int64, error)
	toLLVMValue(llvm.Type, *memoryView) (llvm.Value, error)
	String() string
}

// literalValue contains simple integer values that don't need to be stored in a
// buffer.
type literalValue struct {
	value any
}

// Make a literalValue given the number of bits.
func makeLiteralInt(value uint64, bits int) literalValue {
	switch bits {
	case 128:
		return literalValue{uint128{lo: value}}
	case 64:
		return literalValue{value}
	case 32:
		return literalValue{uint32(value)}
	case 16:
		return literalValue{uint16(value)}
	case 8:
		return literalValue{uint8(value)}
	case 1:
		return literalValue{uint8(value & 1)}
	default:
		panic("unknown integer size")
	}
}

func (v literalValue) len(r *runner) uint32 {
	switch v.value.(type) {
	case uint128:
		return 16
	case uint64:
		return 8
	case uint32:
		return 4
	case uint16:
		return 2
	case uint8:
		return 1
	default:
		panic("unknown value type")
	}
}

func (v literalValue) String() string {
	if n, ok := v.value.(uint128); ok {
		return n.String()
	}
	// Note: passing a nil *runner to v.Int because we know it won't use it.
	n, _ := v.Int(nil)
	return strconv.FormatInt(n, 10)
}

func (v literalValue) clone() value {
	return v
}

func (v literalValue) asPointer(r *runner) (pointerValue, error) {
	return pointerValue{}, errIntegerAsPointer
}

func (v literalValue) asRawValue(r *runner) rawValue {
	var buf []byte
	switch value := v.value.(type) {
	case uint128:
		raw := newRawValue(16)
		value.putBytes(r, raw.buf)
		return raw
	case uint64:
		buf = make([]byte, 8)
		r.byteOrder.PutUint64(buf, value)
	case uint32:
		buf = make([]byte, 4)
		r.byteOrder.PutUint32(buf, uint32(value))
	case uint16:
		buf = make([]byte, 2)
		r.byteOrder.PutUint16(buf, uint16(value))
	case uint8:
		buf = []byte{uint8(value)}
	default:
		panic("unknown value type")
	}
	raw := newRawValue(uint32(len(buf)))
	raw.setBytes(0, buf)
	return raw
}

func (v literalValue) Uint(r *runner) (uint64, error) {
	switch value := v.value.(type) {
	case uint128:
		// The low 64 bits, as used by trunc.
		return value.lo, nil
	case uint64:
		return value, nil
	case uint32:
		return uint64(value), nil
	case uint16:
		return uint64(value), nil
	case uint8:
		return uint64(value), nil
	default:
		panic("inpterp: unknown literal type")
	}
}

func (v literalValue) Int(r *runner) (int64, error) {
	switch value := v.value.(type) {
	case uint128:
		return int64(value.lo), nil
	case uint64:
		return int64(value), nil
	case uint32:
		return int64(int32(value)), nil
	case uint16:
		return int64(int16(value)), nil
	case uint8:
		return int64(int8(value)), nil
	default:
		panic("inpterp: unknown literal type")
	}
}

func (v literalValue) toLLVMValue(llvmType llvm.Type, mem *memoryView) (llvm.Value, error) {
	switch llvmType.TypeKind() {
	case llvm.IntegerTypeKind:
		switch value := v.value.(type) {
		case uint128:
			return value.toLLVMValue(llvmType), nil
		case uint64:
			return llvm.ConstInt(llvmType, value, false), nil
		case uint32:
			return llvm.ConstInt(llvmType, uint64(value), false), nil
		case uint16:
			return llvm.ConstInt(llvmType, uint64(value), false), nil
		case uint8:
			return llvm.ConstInt(llvmType, uint64(value), false), nil
		default:
			return llvm.Value{}, errors.New("interp: unknown literal type")
		}
	case llvm.DoubleTypeKind:
		return llvm.ConstFloat(llvmType, math.Float64frombits(v.value.(uint64))), nil
	case llvm.FloatTypeKind:
		return llvm.ConstFloat(llvmType, float64(math.Float32frombits(v.value.(uint32)))), nil
	default:
		return v.asRawValue(mem.r).toLLVMValue(llvmType, mem)
	}
}

// pointerValue contains a single pointer, with an offset into the underlying
// object.
type pointerValue struct {
	pointer uint64 // low 32 bits are offset, high 32 bits are index
}

func newPointerValue(r *runner, index, offset int) pointerValue {
	return pointerValue{
		pointer: uint64(index)<<32 | uint64(offset),
	}
}

func (v pointerValue) index() uint32 {
	return uint32(v.pointer >> 32)
}

func (v pointerValue) offset() uint32 {
	return uint32(v.pointer)
}

// addOffset essentially does a GEP operation (pointer arithmetic): it adds the
// offset to the pointer. It also checks that the offset doesn't overflow the
// maximum offset size (which is 4GB).
func (v pointerValue) addOffset(offset int64) (pointerValue, error) {
	result := pointerValue{v.pointer + uint64(offset)}
	if checks && v.index() != result.index() {
		return result, fmt.Errorf("interp: offset %d out of range for object %v", offset, v)
	}
	return result, nil
}

func (v pointerValue) len(r *runner) uint32 {
	return r.pointerSize
}

func (v pointerValue) String() string {
	name := strconv.Itoa(int(v.index()))
	if v.offset() == 0 {
		return "<" + name + ">"
	}
	return "<" + name + "+" + strconv.Itoa(int(v.offset())) + ">"
}

func (v pointerValue) clone() value {
	return v
}

func (v pointerValue) asPointer(r *runner) (pointerValue, error) {
	return v, nil
}

func (v pointerValue) asRawValue(r *runner) rawValue {
	rv := newRawValue(r.pointerSize)
	rv.setPointer(v, r.pointerSize)
	return rv
}

func (v pointerValue) Uint(r *runner) (uint64, error) {
	return 0, errUnsupportedInst
}

func (v pointerValue) Int(r *runner) (int64, error) {
	return 0, errUnsupportedInst
}

func (v pointerValue) equal(rhs pointerValue) bool {
	return v.pointer == rhs.pointer
}

func (v pointerValue) llvmValue(mem *memoryView) llvm.Value {
	return mem.get(v.index()).llvmGlobal
}

// toLLVMValue returns the LLVM value for this pointer, which may be a GEP or
// bitcast. The llvm.Type parameter is optional, if omitted the pointer type may
// be different than expected.
func (v pointerValue) toLLVMValue(llvmType llvm.Type, mem *memoryView) (llvm.Value, error) {
	// If a particular LLVM type is requested, cast to it.
	if !llvmType.IsNil() && llvmType.TypeKind() != llvm.PointerTypeKind {
		// The LLVM value has (or should have) the same bytes once compiled, but
		// does not have the right LLVM type. This can happen for example when
		// storing to a struct with a single pointer field: this pointer may
		// then become the value even though the pointer should be wrapped in a
		// struct.
		// This can be worked around by simply converting to a raw value,
		// rawValue knows how to create such structs.
		return v.asRawValue(mem.r).toLLVMValue(llvmType, mem)
	}

	// Obtain the llvmValue, creating it if it doesn't exist yet.
	llvmValue := v.llvmValue(mem)
	if llvmValue.IsNil() {
		// The global does not yet exist. Probably this is the result of a
		// runtime.alloc.
		// First allocate a new global for this object.
		obj := mem.get(v.index())
		alignment := obj.align
		if alignment == 0 {
			// Unknown alignment, perhaps from a direct call to runtime.alloc in
			// the runtime. Use a conservative default instead.
			alignment = mem.r.maxAlign
		}
		var globalType llvm.Type
		if !obj.llvmType.IsNil() {
			// The exact type is known.
			globalType = obj.llvmType
		} else if !obj.llvmLayoutType.IsNil() {
			// The exact type isn't known, but the object layout is known.
			globalType = obj.llvmLayoutType
			// The layout may not span the full size of the global because
			// of repetition. One example would be make([]string, 5) which
			// would be 10 words in size but the layout would only be two
			// words (for the string type).
			typeSize := mem.r.targetData.TypeAllocSize(globalType)
			if typeSize != uint64(obj.size) {
				globalType = llvm.ArrayType(globalType, int(uint64(obj.size)/typeSize))
			}
		}
		if buf := obj.buffer.asRawValue(mem.r); globalType.IsNil() || !buf.fitsType(globalType, mem.r) {
			// The type is unknown or cannot hold a pointer stored as uintptr.
			// Make a type from the buffer instead.
			var err error
			globalType, err = buf.rawLLVMType(mem.r)
			if err != nil {
				return llvm.Value{}, err
			}
		}
		if checks && mem.r.targetData.TypeAllocSize(globalType) != uint64(obj.size) {
			panic("size of the globalType isn't the same as the object size")
		}
		llvmValue = llvm.AddGlobal(mem.r.mod, globalType, obj.globalName)
		obj.llvmGlobal = llvmValue
		mem.put(v.index(), obj)

		// Set the initializer for the global. Do this after creation to avoid
		// infinite recursion between creating the global and creating the
		// contents of the global (if the global contains itself).
		initializer, err := obj.buffer.toLLVMValue(globalType, mem)
		if err != nil {
			return llvm.Value{}, err
		}
		if checks && initializer.Type() != globalType {
			return llvm.Value{}, errors.New("interp: allocated value does not match allocated type")
		}
		llvmValue.SetInitializer(initializer)
		llvmValue.SetAlignment(alignment)

		// It should be included in r.globals because otherwise markExternal
		// would consider it a new global (and would fail to mark this global as
		// having an externa load/store).
		mem.r.globals[llvmValue] = int(v.index())
		llvmValue.SetLinkage(llvm.InternalLinkage)
	}

	if v.offset() != 0 {
		// If there is an offset, make sure to use a GEP to index into the
		// pointer.
		llvmValue = llvm.ConstInBoundsGEP(mem.r.mod.Context().Int8Type(), llvmValue, []llvm.Value{
			llvm.ConstInt(mem.r.mod.Context().Int32Type(), uint64(v.offset()), false),
		})
	}

	return llvmValue, nil
}

// rawValue is a raw memory buffer that can store either pointers or regular
// data. This is the fallback data for everything that isn't clearly a
// literalValue or pointerValue.
type rawValue struct {
	// An integer in buf contains either pointers or bytes.
	// If it is a byte, it is smaller than 256.
	// If it is a pointer, the index is contained in the upper 32 bits and the
	// offset is contained in the lower 32 bits.
	buf []uint64
}

func newRawValue(size uint32) rawValue {
	return rawValue{make([]uint64, size)}
}

// The methods from here to copyFrom are the only ones that use buf directly.

func (v rawValue) len(r *runner) uint32 {
	return uint32(len(v.buf))
}

// slot returns the byte at index i, or the pointer stored there if the value
// is larger than 255.
func (v rawValue) slot(i uint32) uint64 {
	return v.buf[i]
}

// setSlot sets the byte or pointer at index i.
func (v rawValue) setSlot(i uint32, x uint64) {
	v.buf[i] = x
}

// slice returns the part of v from start to end, which shares memory with v.
func (v rawValue) slice(start, end uint32) rawValue {
	return rawValue{v.buf[start:end]}
}

// cloneRaw returns a copy of v that does not share memory with it.
func (v rawValue) cloneRaw() rawValue {
	return rawValue{slices.Clone(v.buf)}
}

func (v rawValue) clone() value {
	return v.cloneRaw()
}

// copyFrom copies src to the start of v, like the copy builtin.
func (v rawValue) copyFrom(src rawValue) {
	copy(v.buf, src.buf)
}

// setBytes stores b at offset.
func (v rawValue) setBytes(offset uint32, b []byte) {
	for i, c := range b {
		v.setSlot(offset+uint32(i), uint64(c))
	}
}

// setPointer stores ptr in the first size slots of v.
func (v rawValue) setPointer(ptr pointerValue, size uint32) {
	for i := range size {
		v.setSlot(i, ptr.pointer)
	}
}

// isPointer returns true if the slot at index i holds a pointer.
func (v rawValue) isPointer(i uint32) bool {
	return v.slot(i) > 255
}

func (v rawValue) String() string {
	n := v.len(nil)
	if n == 2 || n == 4 || n == 8 {
		// Format as a pointer if the entire buf is this pointer.
		if v.isPointer(0) {
			isPointer := true
			for i := range n {
				if v.slot(i) != v.slot(0) {
					isPointer = false
					break
				}
			}
			if isPointer {
				return pointerValue{v.slot(0)}.String()
			}
		}
		// Format as number if none of the buf is a pointer.
		if !v.hasPointer() {
			// Construct a fake runner, which is little endian.
			// We only use String() for debugging, so this is is good enough
			// (the printed value will just be slightly wrong when debugging the
			// interp package with GOOS=mips for example).
			r := &runner{byteOrder: binary.LittleEndian}
			n, _ := v.Int(r)
			return strconv.FormatInt(n, 10)
		}
	}
	return "<[…" + strconv.Itoa(int(n)) + "]>"
}

func (v rawValue) asPointer(r *runner) (pointerValue, error) {
	if !v.isPointer(0) {
		// Probably a null pointer or memory-mapped I/O.
		return pointerValue{}, errIntegerAsPointer
	}
	return pointerValue{v.slot(0)}, nil
}

func (v rawValue) asRawValue(r *runner) rawValue {
	return v
}

func (v rawValue) bytes() ([]byte, error) {
	buf := make([]byte, v.len(nil))
	for i := range buf {
		if v.isPointer(uint32(i)) {
			return nil, errUnsupportedInst
		}
		buf[i] = byte(v.slot(uint32(i)))
	}
	return buf, nil
}

func (v rawValue) Uint(r *runner) (uint64, error) {
	buf, err := v.bytes()
	if err != nil {
		return 0, err
	}

	switch v.len(r) {
	case 1:
		return uint64(buf[0]), nil
	case 2:
		return uint64(r.byteOrder.Uint16(buf)), nil
	case 4:
		return uint64(r.byteOrder.Uint32(buf)), nil
	case 8:
		return r.byteOrder.Uint64(buf), nil
	case 16:
		// The low 64 bits, as used by trunc.
		return uint128FromBytes(r, buf).lo, nil
	default:
		panic("unknown integer size")
	}
}

func (v rawValue) Int(r *runner) (int64, error) {
	n, err := v.Uint(r)
	if err != nil {
		return 0, err
	}
	switch v.len(r) {
	case 1:
		return int64(int8(n)), nil
	case 2:
		return int64(int16(n)), nil
	case 4:
		return int64(int32(n)), nil
	case 8, 16:
		return int64(n), nil
	default:
		panic("unknown integer size")
	}
}

// equal returns true if (and only if) the value matches rhs.
func (v rawValue) equal(rhs rawValue) bool {
	if v.len(nil) != rhs.len(nil) {
		panic("comparing values of different size")
	}
	for i := range v.len(nil) {
		if rhs.slot(i) != v.slot(i) {
			return false
		}
	}
	return true
}

// fitsType returns true if each pointer in this rawValue is a whole pointer in
// a pointer-sized field of llvmType, so that toLLVMValue can write it.
func (v rawValue) fitsType(llvmType llvm.Type, r *runner) bool {
	if !v.hasPointer() {
		return true
	}
	switch llvmType.TypeKind() {
	case llvm.StructTypeKind:
		end := uint32(0)
		for i, fieldType := range llvmType.StructElementTypes() {
			offset := uint32(r.targetData.ElementOffset(llvmType, i))
			if v.slice(end, offset).hasPointer() {
				return false // pointer in padding
			}
			end = offset + uint32(r.targetData.TypeStoreSize(fieldType))
			if !v.slice(offset, end).fitsType(fieldType, r) {
				return false
			}
		}
		return !v.slice(end, v.len(r)).hasPointer()
	case llvm.ArrayTypeKind:
		elementType := llvmType.ElementType()
		elementSize := uint32(r.targetData.TypeAllocSize(elementType))
		for i := range uint32(llvmType.ArrayLength()) {
			if !v.slice(i*elementSize, (i+1)*elementSize).fitsType(elementType, r) {
				return false
			}
		}
		return true
	case llvm.PointerTypeKind, llvm.IntegerTypeKind:
		return v.isWholePointer(r)
	}
	return false
}

// isWholePointer returns true if v is pointer-sized and each slot holds the
// same value.
func (v rawValue) isWholePointer(r *runner) bool {
	if v.len(r) != r.pointerSize {
		return false
	}
	for i := range v.len(r) {
		if v.slot(i) != v.slot(0) {
			return false
		}
	}
	return true
}

// rawLLVMType returns a packed LLVM type with the same size as this rawValue
// and with a pointer field at the offset of each pointer in the buffer.
func (v rawValue) rawLLVMType(r *runner) (llvm.Type, error) {
	ctx := r.mod.Context()
	int8Type := ctx.Int8Type()
	var fields []llvm.Type
	numBytes := 0
	addBytes := func() {
		if numBytes == 1 {
			fields = append(fields, int8Type)
		} else if numBytes > 1 {
			fields = append(fields, llvm.ArrayType(int8Type, numBytes))
		}
		numBytes = 0
	}
	for i := uint32(0); i < v.len(r); {
		if !v.isPointer(i) {
			numBytes++
			i++
			continue
		}
		end := min(i+r.pointerSize, v.len(r))
		if !v.slice(i, end).fitsType(r.dataPtrType, r) {
			return llvm.Type{}, errors.New("interp: cannot write part of a pointer as a constant")
		}
		addBytes()
		fields = append(fields, r.dataPtrType)
		i = end
	}
	addBytes()
	switch len(fields) {
	case 0:
		return llvm.ArrayType(int8Type, 0), nil
	case 1:
		return fields[0], nil
	}
	return ctx.StructType(fields, true), nil
}

// rawLLVMValue returns a llvm.Value for this rawValue, making up a type as it
// goes. The resulting value does not have a specified type, but it will be the
// same size and have the same bytes if it was created with a provided LLVM type
// (through toLLVMValue).
func (v rawValue) rawLLVMValue(mem *memoryView) (llvm.Value, error) {
	llvmType, err := v.rawLLVMType(mem.r)
	if err != nil {
		return llvm.Value{}, err
	}
	return v.toLLVMValue(llvmType, mem)
}

func (v rawValue) toLLVMValue(llvmType llvm.Type, mem *memoryView) (llvm.Value, error) {
	isZero := true
	for i := range v.len(mem.r) {
		if v.slot(i) != 0 {
			isZero = false
			break
		}
	}
	if isZero {
		return llvm.ConstNull(llvmType), nil
	}
	if kind := llvmType.TypeKind(); kind != llvm.StructTypeKind && kind != llvm.ArrayTypeKind && v.hasPointer() {
		// Only a pointer or uintptr element can hold a pointer, and only all of
		// it. Do not write the pointer bytes as zero or as a different pointer.
		if !v.isWholePointer(mem.r) || (kind != llvm.IntegerTypeKind && kind != llvm.PointerTypeKind) {
			return llvm.Value{}, errInvalidPtrToIntSize
		}
	}
	switch llvmType.TypeKind() {
	case llvm.IntegerTypeKind:
		if v.isPointer(0) {
			ptr, err := v.asPointer(mem.r)
			if err != nil {
				panic(err)
			}
			if checks && mem.r.targetData.TypeAllocSize(llvmType) != mem.r.targetData.TypeAllocSize(mem.r.dataPtrType) {
				// Probably trying to serialize a pointer to a byte array,
				// perhaps as a result of rawLLVMValue() in a previous interp
				// run.
				return llvm.Value{}, errInvalidPtrToIntSize
			}
			v, err := ptr.toLLVMValue(llvm.Type{}, mem)
			if err != nil {
				return llvm.Value{}, err
			}
			return llvm.ConstPtrToInt(v, llvmType), nil
		}
		var n uint64
		var err error
		switch llvmType.IntTypeWidth() {
		case 128:
			buf, err := rawValue{v.buf[:16]}.bytes()
			if err != nil {
				return llvm.Value{}, err
			}
			return uint128FromBytes(mem.r, buf).toLLVMValue(llvmType), nil
		case 64:
			n, err = v.slice(0, 8).Uint(mem.r)
		case 32:
			n, err = v.slice(0, 4).Uint(mem.r)
		case 16:
			n, err = v.slice(0, 2).Uint(mem.r)
		case 8:
			n = v.slot(0)
		case 1:
			n = v.slot(0)
			if n != 0 && n != 1 {
				panic("bool must be 0 or 1")
			}
		default:
			return llvm.Value{}, errUnsupportedInst
		}
		if err != nil {
			return llvm.Value{}, err
		}
		return llvm.ConstInt(llvmType, n, false), nil
	case llvm.StructTypeKind:
		fieldTypes := llvmType.StructElementTypes()
		fields := make([]llvm.Value, len(fieldTypes))
		for i, fieldType := range fieldTypes {
			offset := uint32(mem.r.targetData.ElementOffset(llvmType, i))
			field := v.slice(offset, offset+uint32(mem.r.targetData.TypeStoreSize(fieldType)))
			var err error
			fields[i], err = field.toLLVMValue(fieldType, mem)
			if err != nil {
				return llvm.Value{}, err
			}
		}
		// Always use ConstNamedStruct to preserve the exact type identity.
		// ConstStruct creates a literal struct type which may differ from an
		// anonymous identified struct even when structurally identical.
		return llvm.ConstNamedStruct(llvmType, fields), nil
	case llvm.ArrayTypeKind:
		numElements := llvmType.ArrayLength()
		childType := llvmType.ElementType()
		if size := dataElementSize(childType); size != 0 &&
			int(mem.r.targetData.TypeAllocSize(childType)) == size && !v.hasPointer() {
			data := make([]byte, numElements*size)
			swap := mem.r.swapData(size)
			for i := range data {
				data[i] = byte(v.slot(uint32(dataIndex(i, size, swap))))
			}
			return llvm.ConstDataArray(childType, data), nil
		}
		childTypeSize := mem.r.targetData.TypeAllocSize(childType)
		fields := make([]llvm.Value, numElements)
		for i := range fields {
			offset := uint32(i) * uint32(childTypeSize)
			field := v.slice(offset, offset+uint32(childTypeSize))
			var err error
			fields[i], err = field.toLLVMValue(childType, mem)
			if err != nil {
				return llvm.Value{}, err
			}
			if checks && fields[i].Type() != childType {
				panic("child type doesn't match")
			}
		}
		return llvm.ConstArray(childType, fields), nil
	case llvm.PointerTypeKind:
		if v.isPointer(0) {
			// This is a regular pointer.
			llvmValue, err := pointerValue{v.slot(0)}.toLLVMValue(llvm.Type{}, mem)
			if err != nil {
				return llvm.Value{}, err
			}
			if llvmValue.Type() != llvmType {
				if llvmValue.Type().PointerAddressSpace() != llvmType.PointerAddressSpace() {
					// Special case for AVR function pointers.
					// Because go-llvm doesn't have addrspacecast at the moment,
					// do it indirectly with a ptrtoint/inttoptr pair.
					llvmValue = llvm.ConstIntToPtr(llvm.ConstPtrToInt(llvmValue, mem.r.uintptrType), llvmType)
				}
			}
			return llvmValue, nil
		}
		// This is either a null pointer or a raw pointer for memory-mapped I/O
		// (such as 0xe000ed00).
		ptr, err := v.slice(0, mem.r.pointerSize).Uint(mem.r)
		if err != nil {
			return llvm.Value{}, err
		}
		if ptr == 0 {
			// Null pointer.
			return llvm.ConstNull(llvmType), nil
		}
		var ptrValue llvm.Value // the underlying int
		switch mem.r.pointerSize {
		case 8:
			ptrValue = llvm.ConstInt(llvmType.Context().Int64Type(), ptr, false)
		case 4:
			ptrValue = llvm.ConstInt(llvmType.Context().Int32Type(), ptr, false)
		case 2:
			ptrValue = llvm.ConstInt(llvmType.Context().Int16Type(), ptr, false)
		default:
			return llvm.Value{}, errors.New("interp: unknown pointer size")
		}
		return llvm.ConstIntToPtr(ptrValue, llvmType), nil
	case llvm.DoubleTypeKind:
		b, err := v.slice(0, 8).Uint(mem.r)
		if err != nil {
			return llvm.Value{}, err
		}
		f := math.Float64frombits(b)
		return llvm.ConstFloat(llvmType, f), nil
	case llvm.FloatTypeKind:
		b, err := v.slice(0, 4).Uint(mem.r)
		if err != nil {
			return llvm.Value{}, err
		}
		f := math.Float32frombits(uint32(b))
		return llvm.ConstFloat(llvmType, float64(f)), nil
	default:
		return llvm.Value{}, errors.New("interp: todo: raw value to LLVM value: " + llvmType.String())
	}
}

// set returns false if the constant can only be computed at runtime.
func (v *rawValue) set(llvmValue llvm.Value, r *runner) bool {
	if llvmValue.IsNull() {
		// A zero value is common so check that first.
		return true
	}
	if !llvmValue.IsAGlobalValue().IsNil() {
		ptr, err := r.getValue(llvmValue).asPointer(r)
		if err != nil {
			panic(err)
		}
		v.setPointer(ptr, r.pointerSize)
	} else if !llvmValue.IsAConstantExpr().IsNil() {
		switch llvmValue.Opcode() {
		case llvm.BitCast:
			return v.set(llvmValue.Operand(0), r)
		case llvm.IntToPtr, llvm.PtrToInt:
			// These truncate or zero-extend when sizes differ.
			// https://llvm.org/docs/LangRef.html#ptrtoint-to-instruction
			operand := llvmValue.Operand(0)
			src := newRawValue(uint32(r.targetData.TypeAllocSize(operand.Type())))
			if !src.set(operand, r) {
				return false
			}
			size := uint32(r.targetData.TypeAllocSize(llvmValue.Type()))
			if src.len(r) != size && src.hasPointer() {
				return false
			}
			if llvmValue.Type().TypeKind() == llvm.IntegerTypeKind && uint32(llvmValue.Type().IntTypeWidth()) != size*8 {
				// Widths like i1 don't fill their bytes, so leave them for runtime.
				return false
			}
			if src.len(r) != size {
				n, err := src.Uint(r)
				if err != nil {
					return false
				}
				src = makeLiteralInt(n, int(size)*8).asRawValue(r)
			}
			v.slice(0, size).copyFrom(src)
		case llvm.GetElementPtr:
			ptr := llvmValue.Operand(0)
			index := llvmValue.Operand(1)
			numOperands := llvmValue.OperandsCount()
			elementType := llvmValue.GEPSourceElementType()
			// GEP indices are signed.
			// https://llvm.org/docs/LangRef.html#getelementptr-instruction
			totalOffset := int64(r.targetData.TypeAllocSize(elementType)) * index.SExtValue()
			for i := 2; i < numOperands; i++ {
				indexValue := llvmValue.Operand(i)
				if checks && indexValue.IsAConstantInt().IsNil() {
					panic("expected const gep index to be a constant integer")
				}
				index := indexValue.SExtValue()
				switch elementType.TypeKind() {
				case llvm.StructTypeKind:
					// Indexing into a struct field.
					offsetInBytes := r.targetData.ElementOffset(elementType, int(index))
					totalOffset += int64(offsetInBytes)
					elementType = elementType.StructTypeAtIndex(int(index))
				default:
					// Indexing into an array.
					elementType = elementType.ElementType()
					elementSize := r.targetData.TypeAllocSize(elementType)
					totalOffset += index * int64(elementSize)
				}
			}
			ptrSize := r.pointerSize
			base := r.getValue(ptr)
			ptrValue, err := base.asPointer(r)
			if err == errIntegerAsPointer {
				// GEP on a fixed address, for example memory-mapped I/O.
				raw := base.asRawValue(r)
				if raw.hasPointer() {
					return false
				}
				n, err := raw.Uint(r)
				if err != nil {
					return false
				}
				addr := makeLiteralInt(n+uint64(totalOffset), int(ptrSize)*8)
				v.slice(0, ptrSize).copyFrom(addr.asRawValue(r))
				break
			}
			if err != nil {
				panic(err)
			}
			result := pointerValue{ptrValue.pointer + uint64(totalOffset)}
			if result.index() != ptrValue.index() {
				// The offset leaves the object, so leave it for runtime.
				return false
			}
			v.setPointer(result, r.pointerSize)
		case llvm.Add, llvm.Sub, llvm.Mul, llvm.Shl, llvm.LShr, llvm.AShr, llvm.And, llvm.Or, llvm.Xor:
			// The IR builder folds these into constant expressions when both
			// operands are constant. LLVM 17 can emit all of them, LLVM 19 only
			// add, sub, mul and xor, and LLVM 22 and 23 only add, sub and xor.
			// LLVM is removing all but add and sub, so fewer of them reach this
			// point in newer versions.
			// https://discourse.llvm.org/t/rfc-remove-most-constant-expressions/63179
			// rawValue does not evaluate integer arithmetic on pointer data, so
			// return false to leave them for runtime.
			// See https://github.com/tinygo-org/tinygo/issues/2616.
			return false
		case llvm.ICmp:
			// Note: constant icmp isn't supported anymore in LLVM 19.
			// Once we drop support for LLVM 18, this can be removed.
			size := r.targetData.TypeAllocSize(llvmValue.Operand(0).Type())
			lhs := newRawValue(uint32(size))
			rhs := newRawValue(uint32(size))
			if !lhs.set(llvmValue.Operand(0), r) || !rhs.set(llvmValue.Operand(1), r) {
				return false
			}
			result, err := r.interpretICmp(lhs, rhs, llvmValue.IntPredicate(), llvmValue.Operand(0).Type())
			if err != nil {
				return false
			}
			if result {
				v.setSlot(0, 1) // result is true
			} else {
				v.setSlot(0, 0) // result is false
			}
		default:
			llvmValue.Dump()
			println()
			panic("unknown constant expr")
		}
	} else if llvmValue.IsUndef() {
		// Let undef be zero, by lack of an explicit 'undef' marker.
	} else {
		if checks && llvmValue.IsAConstant().IsNil() {
			panic("expected a constant")
		}
		llvmType := llvmValue.Type()
		switch llvmType.TypeKind() {
		case llvm.IntegerTypeKind:
			if llvmType.IntTypeWidth() == 128 {
				constUint128(llvmValue).putBytes(r, v.buf[:16])
				break
			}
			if llvmType.IntTypeWidth() > 64 {
				return false
			}
			n := llvmValue.ZExtValue()
			switch llvmValue.Type().IntTypeWidth() {
			case 64:
				var buf [8]byte
				r.byteOrder.PutUint64(buf[:], n)
				v.setBytes(0, buf[:])
			case 32:
				var buf [4]byte
				r.byteOrder.PutUint32(buf[:], uint32(n))
				v.setBytes(0, buf[:])
			case 16:
				var buf [2]byte
				r.byteOrder.PutUint16(buf[:], uint16(n))
				v.setBytes(0, buf[:])
			case 8, 1:
				v.setSlot(0, n)
			default:
				panic("unknown integer size")
			}
		case llvm.StructTypeKind:
			numElements := llvmType.StructElementTypesCount()
			for i := range numElements {
				offset := uint32(r.targetData.ElementOffset(llvmType, i))
				field := v.slice(offset, v.len(r))
				if !field.set(llvmValue.AggregateElement(i), r) {
					return false
				}
			}
		case llvm.ArrayTypeKind:
			childType := llvmType.ElementType()
			if size := dataElementSize(childType); size != 0 &&
				int(r.targetData.TypeAllocSize(childType)) == size && llvmValue.IsAConstantDataSequential() {
				swap := r.swapData(size)
				for i, b := range llvmValue.RawDataValues() {
					v.setSlot(uint32(dataIndex(i, size, swap)), uint64(b))
				}
				break
			}
			numElements := llvmType.ArrayLength()
			childTypeSize := r.targetData.TypeAllocSize(childType)
			for i := range numElements {
				offset := uint32(i) * uint32(childTypeSize)
				field := v.slice(offset, v.len(r))
				if !field.set(llvmValue.AggregateElement(i), r) {
					return false
				}
			}
		case llvm.DoubleTypeKind:
			f, _ := llvmValue.DoubleValue()
			var buf [8]byte
			r.byteOrder.PutUint64(buf[:], math.Float64bits(f))
			v.setBytes(0, buf[:])
		case llvm.FloatTypeKind:
			f, _ := llvmValue.DoubleValue()
			var buf [4]byte
			r.byteOrder.PutUint32(buf[:], math.Float32bits(float32(f)))
			v.setBytes(0, buf[:])
		default:
			llvmValue.Dump()
			println()
			panic("unknown constant")
		}
	}
	return true
}

// hasPointer returns true if this raw value contains a pointer somewhere in the
// buffer.
func (v rawValue) hasPointer() bool {
	for i := range v.len(nil) {
		if v.isPointer(i) {
			return true
		}
	}
	return false
}

// localValue is a special implementation of the value interface. It is a
// placeholder for other values in instruction operands, and is replaced with
// one of the others before executing.
type localValue struct {
	value llvm.Value
}

func (v localValue) len(r *runner) uint32 {
	panic("interp: localValue.len")
}

func (v localValue) String() string {
	return "<!>"
}

func (v localValue) clone() value {
	panic("interp: localValue.clone()")
}

func (v localValue) asPointer(r *runner) (pointerValue, error) {
	return pointerValue{}, errors.New("interp: localValue.asPointer called")
}

func (v localValue) asRawValue(r *runner) rawValue {
	panic("interp: localValue.asRawValue")
}

func (v localValue) Uint(r *runner) (uint64, error) {
	panic("interp: localValue.Uint")
}

func (v localValue) Int(r *runner) (int64, error) {
	panic("interp: localValue.Int")
}

func (v localValue) toLLVMValue(llvmType llvm.Type, mem *memoryView) (llvm.Value, error) {
	return v.value, nil
}

func (r *runner) getValue(llvmValue llvm.Value) value {
	if checks && llvmValue.IsNil() {
		panic("nil llvmValue")
	}
	if !llvmValue.IsAGlobalValue().IsNil() {
		index, ok := r.globals[llvmValue]
		if !ok {
			obj := object{
				llvmGlobal: llvmValue,
			}
			index = len(r.objects)
			r.globals[llvmValue] = index
			r.objects = append(r.objects, obj)
			if !llvmValue.IsAGlobalVariable().IsNil() {
				obj.size = uint32(r.targetData.TypeAllocSize(llvmValue.GlobalValueType()))
				linkage := llvmValue.Linkage()
				obj.noStore = linkage == llvm.LinkOnceODRLinkage || linkage == llvm.WeakODRLinkage || linkage == llvm.AvailableExternallyLinkage
				if initializer := llvmValue.Initializer(); !initializer.IsNil() && !isPSRAMGlobal(llvmValue) && !isInterposable(linkage) {
					// Treat the global as external if its initializer is only known at runtime.
					buf := r.getValue(initializer)
					if _, ok := buf.(localValue); !ok {
						obj.buffer = buf
						obj.constant = llvmValue.IsGlobalConstant()
					}
				}
			} else if !llvmValue.IsAFunction().IsNil() {
				// OK
			} else {
				panic("interp: unknown global value")
			}
			// Update the object after it has been created. This avoids an
			// infinite recursion when using getValue on a global that contains
			// a reference to itself.
			r.objects[index] = obj
		}
		return newPointerValue(r, index, 0)
	} else if !llvmValue.IsAConstant().IsNil() {
		if !llvmValue.IsAConstantInt().IsNil() {
			if width := llvmValue.Type().IntTypeWidth(); width == 128 {
				return literalValue{constUint128(llvmValue)}
			} else if width > 64 {
				return localValue{llvmValue}
			}
			n := llvmValue.ZExtValue()
			switch llvmValue.Type().IntTypeWidth() {
			case 64:
				return literalValue{n}
			case 32:
				return literalValue{uint32(n)}
			case 16:
				return literalValue{uint16(n)}
			case 8, 1:
				return literalValue{uint8(n)}
			default:
				panic("unknown integer size")
			}
		}
		size := r.targetData.TypeAllocSize(llvmValue.Type())
		v := newRawValue(uint32(size))
		if !v.set(llvmValue, r) {
			return localValue{llvmValue}
		}
		return v
	} else if !llvmValue.IsAInstruction().IsNil() || !llvmValue.IsAArgument().IsNil() {
		return localValue{llvmValue}
	} else if !llvmValue.IsAInlineAsm().IsNil() {
		return localValue{llvmValue}
	} else {
		llvmValue.Dump()
		println()
		panic("unknown value")
	}
}

// readObjectLayout reads the object layout as it is stored by the compiler. It
// returns the size in the number of words and the bitmap.
//
// For details on this format, see src/runtime/gc_precise.go.
func (r *runner) readObjectLayout(layoutValue value) (uint64, *big.Int) {
	pointerSize := layoutValue.len(r)
	if checks && uint64(pointerSize) != r.targetData.TypeAllocSize(r.dataPtrType) {
		panic("inconsistent pointer size")
	}

	// The object layout can be stored in a global variable, directly as an
	// integer value, or can be nil.
	ptr, err := layoutValue.asPointer(r)
	if err == errIntegerAsPointer {
		// It's an integer, which means it's a small object.
		layout, err := layoutValue.Uint(r)
		if err != nil {
			panic("interp: GC layout contains pointer data")
		}
		if layout == 0 {
			panic("runtime.alloc called without a GC layout")
		}
		if layout%2 != 1 {
			// Conservative layouts are reserved for stack storage and cannot
			// reach interpreted heap allocations.
			// Sanity check: the least significant bit must be set. This is how
			// the runtime can separate pointers from integers.
			panic("unexpected layout")
		}

		// Determine format of bitfields in the integer.
		pointerBits := uint64(pointerSize * 8)
		var sizeFieldBits uint64
		switch pointerBits {
		case 16:
			sizeFieldBits = 4
		case 32:
			sizeFieldBits = 5
		case 64:
			sizeFieldBits = 6
		default:
			panic("unknown pointer size")
		}

		// Extract fields.
		objectSizeWords := (layout >> 1) & (1<<sizeFieldBits - 1)
		bitmap := new(big.Int).SetUint64(layout >> (1 + sizeFieldBits))
		return objectSizeWords, bitmap
	}

	// Read the object size in words and the bitmap from the global.
	buf := r.objects[ptr.index()].buffer.(rawValue)
	objectSizeWords, err := buf.slice(0, r.pointerSize).Uint(r)
	if err != nil {
		panic("interp: GC layout contains pointer data")
	}
	rawBytes, err := buf.slice(r.pointerSize, buf.len(r)).bytes()
	if err != nil {
		panic("found pointer in data array?") // sanity check
	}
	reverseBytes(rawBytes) // little-endian to big-endian
	bitmap := new(big.Int).SetBytes(rawBytes)
	return objectSizeWords, bitmap
}

// getLLVMTypeFromLayout returns the 'layout type', which is an approximation of
// the real type. Pointers are in the correct location but the actual object may
// have some additional repetition, for example in the buffer of a slice.
func (r *runner) getLLVMTypeFromLayout(layoutValue value) llvm.Type {
	objectSizeWords, bitmap := r.readObjectLayout(layoutValue)
	if bitmap.BitLen() == 0 {
		// There are no pointers in this object, so treat this as a raw byte
		// buffer. This is important because objects without pointers may have
		// lower alignment.
		return r.mod.Context().Int8Type()
	}

	// Create the LLVM type.
	pointerSize := layoutValue.len(r)
	pointerAlignment := r.targetData.PrefTypeAlignment(r.dataPtrType)
	var fields []llvm.Type
	for i := 0; i < int(objectSizeWords); {
		if bitmap.Bit(i) != 0 {
			// Pointer field.
			fields = append(fields, r.dataPtrType)
			i += int(pointerSize / uint32(pointerAlignment))
		} else {
			// Byte/word field.
			fields = append(fields, r.mod.Context().IntType(pointerAlignment*8))
			i += 1
		}
	}
	var llvmLayoutType llvm.Type
	if len(fields) == 1 {
		llvmLayoutType = fields[0]
	} else {
		llvmLayoutType = r.mod.Context().StructType(fields, false)
	}

	objectSizeBytes := objectSizeWords * uint64(pointerAlignment)
	if checks && r.targetData.TypeAllocSize(llvmLayoutType) != objectSizeBytes {
		panic("unexpected size") // sanity check
	}
	return llvmLayoutType
}

// Reverse a slice of bytes. From the wiki:
// https://github.com/golang/go/wiki/SliceTricks#reversing
func reverseBytes(buf []byte) {
	for i := len(buf)/2 - 1; i >= 0; i-- {
		opp := len(buf) - 1 - i
		buf[i], buf[opp] = buf[opp], buf[i]
	}
}

// isPSRAMGlobal reports whether a global is in the .psram section. PSRAM is off
// when the program is loaded, so these globals get their values at runtime.
func isPSRAMGlobal(global llvm.Value) bool {
	section := global.Section()
	return section == ".psram" || strings.HasPrefix(section, ".psram.")
}

// dataElementSize returns the size of an element of type t in a
// ConstantDataArray, or 0 if interp doesn't handle such arrays in bulk.
func dataElementSize(t llvm.Type) int {
	switch t.TypeKind() {
	case llvm.IntegerTypeKind:
		switch width := t.IntTypeWidth(); width {
		case 8, 16, 32, 64:
			return width / 8
		default:
			return 0
		}
	case llvm.FloatTypeKind:
		return 4
	case llvm.DoubleTypeKind:
		return 8
	default:
		return 0
	}
}

var hostLittleEndian = binary.NativeEndian.Uint16([]byte{1, 0}) == 1

// swapData returns whether elements of this size in LLVM raw data, which is in
// host byte order, must be swapped to the target byte order.
func (r *runner) swapData(size int) bool {
	return size > 1 && (r.byteOrder.Uint16([]byte{1, 0}) == 1) != hostLittleEndian
}

// dataIndex returns the index of byte i of raw data with elements of the given
// size, after an optional swap of the bytes in each element.
func dataIndex(i, size int, swap bool) int {
	if !swap {
		return i
	}
	return i - i%size + size - 1 - i%size
}

// isInterposable reports whether the linker may replace this definition with a
// different one. See https://llvm.org/docs/LangRef.html#linkage-types.
func isInterposable(linkage llvm.Linkage) bool {
	switch linkage {
	case llvm.WeakAnyLinkage, llvm.LinkOnceAnyLinkage, llvm.CommonLinkage, llvm.ExternalWeakLinkage:
		return true
	}
	return false
}

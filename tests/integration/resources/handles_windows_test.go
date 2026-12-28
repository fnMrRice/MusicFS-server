//go:build windows

package resources_test

import (
	"fmt"
	"os"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// NtQueryObject 的 ObjectTypesInformation 只读取内核对象类型字典。
// 实际句柄表通过 ProcessHandleInformation 限定在已核实的测试进程。
var objectTypes = sync.OnceValues(readObjectTypes)

type objectTypeInfo struct {
	Name  windows.NTUnicodeString
	_     [18]uint32
	_     [2]byte
	Index byte
	_     byte
	_     [3]uint32
}

type handleInfo struct {
	_         [3]uintptr
	_         uint32
	TypeIndex uint32
	_         [2]uint32
}

func queryBuffer(query func(unsafe.Pointer, uint32, *uint32) error) ([]byte, error) {
	for size := uint32(32 << 10); size <= 16<<20; {
		buf := make([]byte, size)
		var written uint32
		err := query(unsafe.Pointer(&buf[0]), size, &written)
		switch err {
		case nil:
			if written > size {
				return nil, fmt.Errorf("invalid native query length: %d", written)
			}
			return buf[:written], nil
		case windows.STATUS_INFO_LENGTH_MISMATCH, windows.STATUS_BUFFER_TOO_SMALL, windows.STATUS_BUFFER_OVERFLOW:
			size = max(size*2, written)
		default:
			return nil, err
		}
	}
	return nil, fmt.Errorf("native query exceeds buffer limit")
}

func readObjectTypes() (map[uint32]string, error) {
	proc := windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQueryObject")
	const objectTypesInformation = 3
	buf, err := queryBuffer(func(ptr unsafe.Pointer, size uint32, written *uint32) error {
		status, _, _ := proc.Call(0, objectTypesInformation, uintptr(ptr), uintptr(size), uintptr(unsafe.Pointer(written)))
		if status != 0 {
			return windows.NTStatus(status)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("query object types: %w", err)
	}
	const align = int(unsafe.Sizeof(uintptr(0)))
	const header = int(unsafe.Sizeof(objectTypeInfo{}))
	if len(buf) < align {
		return nil, fmt.Errorf("missing object types header")
	}
	n := *(*uint32)(unsafe.Pointer(&buf[0]))
	types := map[uint32]string{}
	pos := align
	for range n {
		if pos+header > len(buf) {
			return nil, fmt.Errorf("invalid object type entry")
		}
		entry := (*objectTypeInfo)(unsafe.Pointer(&buf[pos]))
		pos += header
		length := int(entry.Name.Length)
		if length == 0 || length%2 != 0 || length > int(entry.Name.MaximumLength) || pos+length > len(buf) {
			return nil, fmt.Errorf("invalid object type name")
		}
		types[uint32(entry.Index)] = windows.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Pointer(&buf[pos])), length/2))
		pos = (pos + int(entry.Name.MaximumLength) + align - 1) &^ (align - 1)
	}
	return types, nil
}

func measureHandles(p *processSample) error {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION, false, p.PID)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return err
	}
	if !p.CreatedAt.Equal(time.Unix(0, created.Nanoseconds())) {
		return fmt.Errorf("process ID was reused")
	}
	types, err := objectTypes()
	if err != nil {
		return err
	}
	buf, err := queryBuffer(func(ptr unsafe.Pointer, size uint32, written *uint32) error {
		return windows.NtQueryInformationProcess(h, windows.ProcessHandleInformation, ptr, size, written)
	})
	if err != nil {
		return fmt.Errorf("query process handles: %w", err)
	}
	const header = 2 * unsafe.Sizeof(uintptr(0))
	const width = unsafe.Sizeof(handleInfo{})
	if uintptr(len(buf)) < header {
		return fmt.Errorf("missing process handle header")
	}
	n := *(*uintptr)(unsafe.Pointer(&buf[0]))
	if n > (uintptr(len(buf))-header)/width {
		return fmt.Errorf("invalid process handle count: %d", n)
	}
	p.Handles = uint32(n)
	p.HandleTypes = map[string]uint32{}
	for i := range n {
		index := (*handleInfo)(unsafe.Pointer(&buf[header+i*width])).TypeIndex
		name, ok := types[index]
		if !ok {
			name = fmt.Sprintf("Type-%d", index)
		}
		p.HandleTypes[name]++
	}
	return nil
}

func TestResourceProcessHandleTypes(t *testing.T) {
	event, err := windows.CreateEvent(nil, 0, 0, nil)
	check(t, err)
	defer windows.CloseHandle(event)
	file, err := os.CreateTemp(t.TempDir(), "sample")
	check(t, err)
	defer file.Close()
	p, err := measureProcess(uint32(os.Getpid()))
	check(t, err)
	check(t, measureHandles(&p))
	if p.HandleTypes["File"] == 0 || p.HandleTypes["Event"] == 0 {
		t.Fatalf("missing live handle types: %+v", p.HandleTypes)
	}
	var total uint32
	for _, count := range p.HandleTypes {
		total += count
	}
	if total != p.Handles {
		t.Fatalf("handle types add up to %d, expected %d", total, p.Handles)
	}
	p.CreatedAt = p.CreatedAt.Add(-time.Second)
	if measureHandles(&p) == nil {
		t.Fatal("accepted a reused process ID")
	}
}

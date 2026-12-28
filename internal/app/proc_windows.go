package app

import (
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
	"unsafe"
)

var (
	iphlpapi                    = syscall.NewLazyDLL("iphlpapi.dll")
	procGetExtendedTcpTable     = iphlpapi.NewProc("GetExtendedTcpTable")
	kernel32                    = syscall.NewLazyDLL("kernel32.dll")
	procQueryFullProcessImageNm = kernel32.NewProc("QueryFullProcessImageNameW")
	shell32                     = syscall.NewLazyDLL("shell32.dll")
	procShellExecuteW           = shell32.NewProc("ShellExecuteW")
)

const (
	afInet                   = 2
	tcpTableOwnerPIDListener = 3
	processQueryLimitedInfo  = 0x1000
	processSynchronize       = 0x00100000
)

// tcpRow là một dòng của bảng MIB_TCPTABLE_OWNER_PID: một cổng TCP đang nghe và tiến trình giữ nó.
type tcpRow struct {
	State, LocalAddr, LocalPort, RemoteAddr, RemotePort, PID uint32
}

// portOwner tra tiến trình đang nghe ở cổng của addr: số tiến trình và tên dạng "ten.exe (PID 123)". Không tra được thì
// trả về 0 và chuỗi rỗng.
func portOwner(addr string) (int, string) {
	_, portText, err := net.SplitHostPort(addr)
	if err != nil {
		return 0, ""
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return 0, ""
	}
	var size uint32
	procGetExtendedTcpTable.Call(0, uintptr(unsafe.Pointer(&size)), 0, afInet, tcpTableOwnerPIDListener, 0)
	if size == 0 {
		return 0, ""
	}
	buf := make([]byte, size+4096) // bảng có thể lớn thêm giữa hai lần gọi
	size = uint32(len(buf))
	if ret, _, _ := procGetExtendedTcpTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, afInet, tcpTableOwnerPIDListener, 0); ret != 0 {
		return 0, ""
	}
	count := *(*uint32)(unsafe.Pointer(&buf[0]))
	rowSize := unsafe.Sizeof(tcpRow{})
	for i := uintptr(0); i < uintptr(count); i++ {
		offset := 4 + i*rowSize
		if offset+rowSize > uintptr(len(buf)) {
			break
		}
		row := (*tcpRow)(unsafe.Pointer(&buf[offset]))
		// Cổng nằm ở 16 bit thấp, theo thứ tự byte của mạng.
		if p := int(row.LocalPort&0xff)<<8 | int(row.LocalPort>>8&0xff); p == port {
			pid := int(row.PID)
			return pid, fmt.Sprintf("%s (PID %d)", processName(pid), pid)
		}
	}
	return 0, ""
}

// processName là tên file chạy của tiến trình pid; không đọc được thì trả về "chương trình".
func processName(pid int) string {
	h, err := syscall.OpenProcess(processQueryLimitedInfo, false, uint32(pid))
	if err != nil {
		return "chương trình"
	}
	defer syscall.CloseHandle(h)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if ret, _, _ := procQueryFullProcessImageNm.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); ret == 0 {
		return "chương trình"
	}
	return filepath.Base(syscall.UTF16ToString(buf[:n]))
}

// waitExit chờ tiến trình pid thoát, tối đa limit. Trả về true nếu nó đã thoát (hoặc không còn tồn tại).
func waitExit(pid int, limit time.Duration) bool {
	h, err := syscall.OpenProcess(processSynchronize, false, uint32(pid))
	if err != nil {
		// Không mở được: tiến trình đã thoát, hoặc thuộc người dùng khác. Coi cổng là bằng chứng.
		return true
	}
	defer syscall.CloseHandle(h)
	event, _ := syscall.WaitForSingleObject(h, uint32(limit/time.Millisecond))
	return event == syscall.WAIT_OBJECT_0
}

// openURL nhờ Windows mở url bằng chương trình mặc định cho nó, tức trình duyệt.
func openURL(url string) error {
	verb, _ := syscall.UTF16PtrFromString("open")
	target, err := syscall.UTF16PtrFromString(url)
	if err != nil {
		return err
	}
	const showNormal = 1
	// ShellExecute trả về số lớn hơn 32 khi thành công.
	if ret, _, _ := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(target)), 0, 0, showNormal); ret <= 32 {
		return fmt.Errorf("Windows không mở được %s (mã %d)", url, ret)
	}
	return nil
}

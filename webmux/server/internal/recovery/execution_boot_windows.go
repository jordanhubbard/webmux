package recovery

import (
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func currentExecutionBoot() *ExecutionBoot {
	// The OS maintains this counter across Windows starts. A missing value
	// leaves reboot recovery manual. Wall-clock adjustments cannot prove a new boot.
	counter, err := registry.OpenKey(registry.LOCAL_MACHINE,
		`SYSTEM\CurrentControlSet\Control\Session Manager\Memory Management\PrefetchParameters`, registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	defer counter.Close()
	boot, kind, err := counter.GetIntegerValue("BootId")
	if err != nil || kind != registry.DWORD {
		return nil
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Cryptography`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return nil
	}
	defer key.Close()
	machine, _, err := key.GetStringValue("MachineGuid")
	if err != nil || machine == "" {
		return nil
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil
	}
	return hashExecutionBoot(strings.ToLower(machine)+":"+user.User.Sid.String(), strconv.FormatUint(boot, 10))
}

// 开启通知 wherever it is offered outside the settings page: asks the system or browser and registers this device.
import { useQueryClient } from "@tanstack/vue-query";
import { fetchMyNotifications, notificationKeys } from "@/api/notifications";
import { useAction } from "@/api/mutations";
import { deviceKind } from "@/lib/notifications";
import { announceEnabled, enableThisDevice, type DevicePermission } from "@/lib/pushDevice";

export function useEnablePush(done?: () => void) {
  const qc = useQueryClient();
  return useAction<DevicePermission>(
    async () => {
      const mine = await qc.fetchQuery({ queryKey: notificationKeys.mine, queryFn: fetchMyNotifications, staleTime: 60_000 });
      return enableThisDevice(deviceKind(), mine.push.vapid_public_key);
    },
    {
      invalidate: [notificationKeys.devices],
      onSuccess: (p) => {
        announceEnabled(p);
        done?.();
      },
    },
  );
}

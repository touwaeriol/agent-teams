// System notifications API: the user's settings and push devices (设置 → 通知), the admin's APNs config.
import { useQuery } from "@tanstack/vue-query";
import { client, unwrap } from "./client";
import { useOptimisticAction } from "./mutations";
import type { MyNotificationsView, NotificationSettings, PushAdminInput, PushDeviceInput } from "./views";

export const notificationKeys = {
  mine: ["me", "notifications"] as const,
  devices: ["me", "push-devices"] as const,
  admin: ["admin", "push"] as const,
};

export const fetchMyNotifications = () => unwrap(client.GET("/api/me/notifications"));

export const useMyNotifications = () => useQuery({ queryKey: notificationKeys.mine, queryFn: fetchMyNotifications });

export const usePushDevices = () =>
  useQuery({ queryKey: notificationKeys.devices, queryFn: async () => (await unwrap(client.GET("/api/me/push-devices"))).items ?? [] });

export const usePushAdmin = () => useQuery({ queryKey: notificationKeys.admin, queryFn: () => unwrap(client.GET("/api/admin/push")) });

export const notifications = {
  save: (body: NotificationSettings) => unwrap(client.PUT("/api/me/notifications", { body })),
  test: (device_id?: string) => unwrap(client.POST("/api/me/notifications/test", { body: device_id ? { device_id } : {} })),
  register: (body: PushDeviceInput) => unwrap(client.POST("/api/me/push-devices", { body })),
  removeDevice: (id: string) => unwrap(client.DELETE("/api/me/push-devices/{id}", { params: { path: { id } } })),
  saveAdmin: (body: PushAdminInput) => unwrap(client.PUT("/api/admin/push", { body })),
};

/** Saves the whole settings: shown at once, back to what they were when the server refuses. */
export const useSaveNotifications = () =>
  useOptimisticAction((body: NotificationSettings) => notifications.save(body), {
    key: () => notificationKeys.mine,
    apply: (view: MyNotificationsView, settings) => ({ ...view, settings }),
    answer: (view) => view,
  });

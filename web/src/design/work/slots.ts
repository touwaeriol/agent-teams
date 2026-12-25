// 别的块提供的组件（首页块的里程碑列表、外壳块的 首页/统筹 切换）。没合并进来时用自己的占位，合并后自动换成真的。
import type { Component } from "vue";
import MilestoneFallback from "./MilestoneFallback.vue";
import ProjectTabsFallback from "./ProjectTabsFallback.vue";

const found = import.meta.glob<{ default: Component }>(["/src/design/home/MilestoneList.vue", "/src/components/shell/ProjectTabs.vue"], { eager: true });
export const MilestoneList: Component = found["/src/design/home/MilestoneList.vue"]?.default ?? MilestoneFallback;
export const ProjectTabs: Component = found["/src/components/shell/ProjectTabs.vue"]?.default ?? ProjectTabsFallback;

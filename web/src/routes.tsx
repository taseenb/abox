import { lazy } from "react";

import { Redirect, type RouteDef } from "@/lib/router";
import { OverviewPage } from "@/views/overview";

/** Every page but the overview (the landing page) loads on demand: each view is a chunk of its own. */
const SwarmPage = lazy(() => import("@/views/swarm").then((m) => ({ default: m.SwarmPage })));
const RunsPage = lazy(() => import("@/views/runs").then((m) => ({ default: m.RunsPage })));
const TasksPage = lazy(() => import("@/views/tasks").then((m) => ({ default: m.TasksPage })));
const TaskDetailPage = lazy(() => import("@/views/task-detail").then((m) => ({ default: m.TaskDetailPage })));
const RunDetailPage = lazy(() => import("@/views/run-detail").then((m) => ({ default: m.RunDetailPage })));
const StatsPage = lazy(() => import("@/views/stats").then((m) => ({ default: m.StatsPage })));
const SearchPage = lazy(() => import("@/views/search").then((m) => ({ default: m.SearchPage })));
const LogsPage = lazy(() => import("@/views/logs").then((m) => ({ default: m.LogsPage })));
const AskPage = lazy(() => import("@/views/ask").then((m) => ({ default: m.AskPage })));
const AuditPage = lazy(() => import("@/views/health-audit").then((m) => ({ default: m.AuditPage })));
const DoctorPage = lazy(() => import("@/views/health-doctor").then((m) => ({ default: m.DoctorPage })));
const HarnessesPage = lazy(() => import("@/views/health-harnesses").then((m) => ({ default: m.HarnessesPage })));
const HealthPage = lazy(() => import("@/views/health").then((m) => ({ default: m.HealthPage })));
const ConfigBoxesPage = lazy(() => import("@/views/config-boxes").then((m) => ({ default: m.ConfigBoxesPage })));
const ConfigEditorPage = lazy(() => import("@/views/config-editor").then((m) => ({ default: m.ConfigEditorPage })));
const ConfigExtensionsPage = lazy(() => import("@/views/config-extensions").then((m) => ({ default: m.ConfigExtensionsPage })));
const ConfigLimitsPage = lazy(() => import("@/views/config-limits").then((m) => ({ default: m.ConfigLimitsPage })));
const ConfigPromptsPage = lazy(() => import("@/views/config-prompts").then((m) => ({ default: m.ConfigPromptsPage })));
const ConfigSkillsPage = lazy(() => import("@/views/config-skills").then((m) => ({ default: m.ConfigSkillsPage })));
const ConfigReposPage = lazy(() => import("@/views/config-repos").then((m) => ({ default: m.ConfigReposPage })));
const ConfigProjectsPage = lazy(() => import("@/views/config-projects").then((m) => ({ default: m.ConfigProjectsPage })));
const ConfigPeoplePage = lazy(() => import("@/views/config-people").then((m) => ({ default: m.ConfigPeoplePage })));
const SettingsCredentialsPage = lazy(() => import("@/views/settings-credentials").then((m) => ({ default: m.SettingsCredentialsPage })));
const SettingsExtensionPage = lazy(() => import("@/views/settings-page").then((m) => ({ default: m.SettingsExtensionPage })));
const SettingsIndex = lazy(() => import("@/views/settings-page").then((m) => ({ default: m.SettingsIndex })));
const SettingsModelsPage = lazy(() => import("@/views/settings-models").then((m) => ({ default: m.SettingsModelsPage })));
const SettingsProvidersPage = lazy(() => import("@/views/settings-providers").then((m) => ({ default: m.SettingsProvidersPage })));
/** The design reference, in development builds only: a production build has neither the view nor its route. */
const LookPage = import.meta.env.DEV ? lazy(() => import("@/views/look").then((m) => ({ default: m.LookPage }))) : null;

export const ROUTES: RouteDef[] = [
  { path: "/", element: <OverviewPage /> },
  { path: "/swarm", element: <SwarmPage /> },
  { path: "/runs", element: <RunsPage /> },
  { path: "/runs/:runId", element: <RunDetailPage /> },
  { path: "/tasks", element: <TasksPage /> },
  { path: "/tasks/:key", element: <TaskDetailPage /> },
  { path: "/stats", element: <StatsPage /> },
  { path: "/search", element: <SearchPage /> },
  { path: "/logs", element: <LogsPage /> },
  { path: "/ask", element: <AskPage /> },
  { path: "/health", element: <HealthPage /> },
  { path: "/health/harnesses", element: <HarnessesPage /> },
  { path: "/health/doctor", element: <DoctorPage /> },
  { path: "/health/audit", element: <AuditPage /> },
  ...(LookPage !== null ? [{ path: "/look", element: <LookPage /> }] : []),
  { path: "/settings", element: <SettingsIndex /> },
  { path: "/settings/x/:id", element: <SettingsExtensionPage /> },
  { path: "/settings/providers", element: <SettingsProvidersPage /> },
  { path: "/settings/models", element: <SettingsModelsPage /> },
  { path: "/settings/credentials", element: <SettingsCredentialsPage /> },
  { path: "/config", element: <Redirect to="/config/repos" /> },
  { path: "/config/repos", element: <ConfigReposPage /> },
  { path: "/config/projects", element: <ConfigProjectsPage /> },
  { path: "/config/people", element: <ConfigPeoplePage /> },
  { path: "/config/extensions", element: <ConfigExtensionsPage /> },
  { path: "/config/limits", element: <ConfigLimitsPage /> },
  { path: "/config/prompts", element: <ConfigPromptsPage /> },
  { path: "/config/skills", element: <ConfigSkillsPage /> },
  { path: "/config/editor", element: <ConfigEditorPage /> },
  { path: "/config/boxes", element: <ConfigBoxesPage /> },
  // the login link lands on `/`; `/login` only exists for a person who types it while logged in
  { path: "/login", element: <Redirect to="/" /> },
];

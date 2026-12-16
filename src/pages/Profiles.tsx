import React, { useState, useEffect, useRef, useCallback } from 'react';
import { createPortal } from 'react-dom';
import { useTranslation } from 'react-i18next';
import { useDropdownPosition } from '../hooks/useDropdownPosition';
import { Download, RefreshCw, Plus, MoreVertical, Trash2, Loader2, Edit2, FileText, GripVertical, X, Search, Clock, Inbox, Activity, Globe, CalendarClock, History } from 'lucide-react';
import { motion, AnimatePresence } from 'framer-motion';
import { cn } from '../lib/utils';
import { Button } from '../components/ui/Button';
import { Input } from '../components/ui/Field';
import { Badge, Card } from '../components/ui/Surface';
import { RowDropdown } from '../components/ui/RowDropdown';
import { useNotificationState, NotificationList, useConfirm } from '../components/ui/Notification';
import { formatRelativeTime } from '../shared/date-utils';
import { ViewConfigModal } from '../components/ui/ViewConfigModal';
import { ProfileNodesModal } from '../components/ProfileNodesModal';
import Sortable from 'sortablejs';
import './Profiles.css';

/** 格式化更新间隔显示 */
function formatInterval(seconds: number | undefined, t: (key: string, options?: Record<string, unknown>) => string): string {
  if (seconds === 0 || !seconds) return t('profiles.noAutoUpdate');
  if (seconds < 60) return t('profiles.intervalSeconds', { count: seconds });
  if (seconds < 3600) return t('profiles.intervalMinutes', { count: Math.round(seconds / 60) });
  if (seconds < 86400) return t('profiles.intervalHours', { count: (seconds / 3600).toFixed(1) });
  return t('profiles.intervalDays', { count: Math.round(seconds / 86400) });
}

/** 订阅用户信息（从 Subscription-Userinfo 响应头解析） */
interface SubscriptionUserinfo {
  upload: number;
  download: number;
  total: number;
  expire: number;
}

interface Profile {
  id: string;
  name: string;
  type: 'remote' | 'local';
  url: string;
  path: string;
  last_update: string;
  /** 更新间隔（秒），0 或 undefined 表示不自动更新 */
  updateInterval?: number;
  /** 订阅用户信息（流量、过期时间） */
  subscriptionUserinfo?: SubscriptionUserinfo;
}

/** 格式化字节为可读字符串 */
function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  if (bytes < 1024 ** 4) return `${(bytes / (1024 ** 3)).toFixed(1)} GB`;
  return `${(bytes / (1024 ** 4)).toFixed(1)} TB`;
}

/** 格式化过期时间戳（Unix 秒），0 表示长期有效 */
function formatExpire(expire: number, t: (key: string) => string): string {
  if (!expire) return t('profiles.expireLongTerm');
  const date = new Date(expire * 1000);
  if (isNaN(date.getTime())) return '—';
  const y = date.getFullYear();
  const m = String(date.getMonth() + 1).padStart(2, '0');
  const d = String(date.getDate()).padStart(2, '0');

  return `${y}-${m}-${d}`;
}

/** 提取订阅地址的主机名，解析失败时原样返回 */
function getProfileHost(url?: string): string {
  if (!url) return '';
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

/** 提取本地配置文件名 */
function getProfileFileName(path?: string): string {
  if (!path) return '';
  const parts = path.split(/[\\/]/).filter(Boolean);
  return parts[parts.length - 1] || path;
}

interface ProfilesProps {
  isActive?: boolean;
}

export function Profiles({ isActive = true }: ProfilesProps) {
const { t } = useTranslation();
const [profiles, setProfiles] = useState<Profile[]>([]);
  const [nodeCounts, setNodeCounts] = useState<Record<string, number>>({});
  const [urlInput, setUrlInput] = useState('');
  const [loading, setLoading] = useState(false);
  const [updatingId, setUpdatingId] = useState<string | null>(null);
  const { notifications, addNotification, removeNotification } = useNotificationState();
  const { confirm, ConfirmDialog } = useConfirm();
  const [refreshSeed, setRefreshSeed] = useState(0);

  const [editingProfile, setEditingProfile] = useState<Profile | null>(null);
  const [editName, setEditName] = useState('');
  const [editUrl, setEditUrl] = useState('');
  const [editInterval, setEditInterval] = useState(0);

  const [editingContentProfile, setEditingContentProfile] = useState<Profile | null>(null);
  const [editContent, setEditContent] = useState('');
  const [contentLoading, setContentLoading] = useState(false);
  const [viewingNodesProfile, setViewingNodesProfile] = useState<Profile | null>(null);

  const [openDropdownId, setOpenDropdownId] = useState<string | null>(null);
  const { position: dropdownPosition, calculatePosition } = useDropdownPosition({ menuWidth: 144, menuHeight: 190 });
  const dropdownButtonRefs = useRef<{ [key: string]: HTMLButtonElement | null }>({});

  // 搜索状态
  const [searchQuery, setSearchQuery] = useState('');

  // 拖拽排序相关
  const gridRef = useRef<HTMLDivElement>(null);
  const sortableRef = useRef<Sortable | null>(null);
  const profilesRef = useRef<Profile[]>(profiles);

  // 保持 profilesRef 最新
  useEffect(() => {
    profilesRef.current = profiles;
  }, [profiles]);

  useEffect(() => {
    const handleClickOutside = (e: MouseEvent) => {
      // Don't close if clicking on the dropdown menu itself
      const target = e.target as HTMLElement;
      if (target.closest('.dropdown-menu')) return;
      setOpenDropdownId(null);
    };
    document.addEventListener('click', handleClickOutside);
    return () => document.removeEventListener('click', handleClickOutside);
  }, []);

  // 页面激活时刷新数据
  useEffect(() => {
    if (isActive) {
      setRefreshSeed(prev => prev + 1);
    }
  }, [isActive]);

    const handleOpenDropdown = (e: React.MouseEvent, profileId: string) => {
        e.stopPropagation();
        const button = dropdownButtonRefs.current[profileId];
        if (button) {
            calculatePosition(button);
        }
        setOpenDropdownId(openDropdownId === profileId ? null : profileId);
    };

  const loadProfiles = async () => {
    try {
      const data = await window.ipcRenderer.db.getProfiles();
      setProfiles(data);
      // 异步加载每个 profile 的节点数（后端有内存缓存，不会重复解析）
      const counts: Record<string, number> = {};
      await Promise.all(data.map(async (p: Profile) => {
        try {
          const nodes = await window.ipcRenderer.db.getProfileNodes(p.id);
          counts[p.id] = nodes.length;
        } catch {
          counts[p.id] = 0;
        }
      }));
      setNodeCounts(counts);
    } catch (err) {
      console.error('Failed to load profiles', err);
    }
  };

  useEffect(() => {
    loadProfiles();
  }, [refreshSeed]);

  const refreshGroups = async () => {
    await loadProfiles();
    try {
      await window.ipcRenderer.core.generateConfig();
    } catch (err: any) {
      addNotification(`订阅已保存，全局分组未更新：${err.message}`, 'error');
    }
  };

  const handleUpdate = async (e: React.MouseEvent, id: string) => {
    e.stopPropagation();
    
    setUpdatingId(id);
    try {
      await window.ipcRenderer.core.updateProfile(id);
      await refreshGroups();
      
      addNotification(t('profiles.profileUpdated'));
    } catch (err: any) {
      console.error('Failed to update profile', err);
      addNotification(`${t('profiles.updateFailed')}: ${err.message}`, 'error');
    } finally {
      setUpdatingId(null);
    }
  };

  const handleDownload = async () => {
    if (!urlInput || loading) return;
    await handleDownloadFromUrl(urlInput);
  };

  const handleDownloadFromUrl = async (url: string) => {
    if (!url || loading) return;
    setLoading(true);
    try {
      await window.ipcRenderer.core.addSubscriptionProfile(url);
      setUrlInput('');
      await refreshGroups();
      addNotification(t('profiles.profileAdded'));
    } catch (err) {
      console.error('Failed to add subscription', err);
      addNotification(`${t('profiles.addFailed')}: ${err?.message || 'Unknown'}`, 'error');
    } finally {
      setLoading(false);
      setUpdatingId(null);
    }
  };

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === 'Enter' && !loading) {
      handleDownload();
    }
  };

  const handleImportLocal = async () => {
    try {
      const profileId = await window.ipcRenderer.core.importLocalProfile();
      if (profileId) {
        await refreshGroups();
        addNotification(t('profiles.profileImported'));
      }
    } catch (err: any) {
      console.error('Failed to import local profile', err);
      addNotification(err.message || t('profiles.addFailed'), 'error');
    }
  };

  const handleDelete = async (id: string) => {
    setOpenDropdownId(null);
    const confirmed = await confirm({
      title: t('profiles.deleteConfirm'),
      message: t('profiles.deleteConfirmMessage'),
      confirmText: t('profiles.delete'),
      cancelText: t('common.cancel'),
      variant: 'danger'
    });
    if (!confirmed) return;
    try {
      await window.ipcRenderer.db.deleteProfile(id);
      const remaining = await window.ipcRenderer.db.getProfiles();
      if (remaining.length) await refreshGroups();
      else {
        await loadProfiles();
        if (await window.ipcRenderer.core.isRunning()) await window.ipcRenderer.core.stop();
      }
      addNotification(t('profiles.profileDeleted'));
    } catch (err) {
      console.error('Failed to delete profile', err);
      addNotification(t('profiles.updateFailed'), 'error');
    }
  };

  const openEditDetails = (profile: Profile) => {
    setEditingProfile(profile);
    setEditName(profile.name);
    setEditUrl(profile.url || '');
    setEditInterval(profile.updateInterval || 0);
  };

  const handleSaveDetails = async () => {
    if (!editingProfile) return;
    const trimmedName = editName.trim();
    // 订阅名称会作为节点前缀，必须非空且唯一（新建远程时留空则由系统自动命名）。
    if (trimmedName && profiles.some(p => p.id !== editingProfile.id && p.name.trim() === trimmedName)) {
      addNotification(t('profiles.nameDuplicate'), 'error');
      return;
    }
    // 添加/编辑订阅都必须手动填写名称，不再自动使用域名或文件名命名。
    if (!trimmedName) {
      addNotification(t('profiles.nameRequired'), 'error');
      return;
    }
    try {
      // 新建远程配置
      if (editingProfile.id === '__new_remote__') {
        if (!editUrl.trim()) return;
        setLoading(true);
        try {
          const profileId = await window.ipcRenderer.core.addSubscriptionProfile(editUrl.trim());
          // 使用用户手动填写的订阅名称和更新间隔
          try {
            await window.ipcRenderer.db.updateProfileDetails(profileId, trimmedName, editUrl.trim(), editInterval || undefined);
          } catch (err: any) {
            console.error('Failed to update new profile details', err);
            addNotification(err?.message || t('profiles.updateFailed'), 'error');
          }
          await refreshGroups();
          addNotification(t('profiles.profileAdded'));
        } catch (err: any) {
          console.error('Failed to add subscription', err);
          addNotification(`${t('profiles.addFailed')}: ${err?.message || 'Unknown'}`, 'error');
        } finally {
          setLoading(false);
          setUpdatingId(null);
        }
        setEditingProfile(null);
        return;
      }
      // 编辑已有配置；名称会改变节点 tag 前缀，需要重新生成配置
      await window.ipcRenderer.db.updateProfileDetails(editingProfile.id, trimmedName, editUrl, editInterval);
      await refreshGroups();
      addNotification(t('profiles.profileUpdated'));
      setEditingProfile(null);
    } catch (err: any) {
      console.error('Failed to update profile details', err);
      addNotification(err.message || t('profiles.updateFailed'), 'error');
    }
  };

  const openEditContent = async (profile: Profile) => {
    setEditingContentProfile(profile);
    setEditContent('');
    setContentLoading(true);

    try {
      const content = await window.ipcRenderer.db.getProfileContent(profile.id);
      let displayContent = content ?? '';
      // Attempt to pretty-print JSON if possible, else show raw content
      if (displayContent && typeof displayContent === 'string' && displayContent.trim().startsWith('{')) {
        try {
          displayContent = JSON.stringify(JSON.parse(displayContent), null, 2);
        } catch {
          // ignore parsing errors, show raw
        }
      }
      setEditContent(displayContent);
    } catch (err) {
      console.error('Failed to load profile content', err);
      addNotification(t('profiles.loadContentFailed'), 'error');
      setEditingContentProfile(null);
    } finally {
      setContentLoading(false);
    }
  };

  const closeContentModal = () => {
    setEditingContentProfile(null);
    setContentLoading(false);
  };

  const handleCopyContent = async () => {
    if (!editContent) return;
    try {
      await navigator.clipboard.writeText(editContent);
      addNotification(t('profiles.copiedToClipboard'));
    } catch (err) {
      addNotification(t('profiles.copyFailed'), 'error');
    }
  };

  // 拖拽排序：保存新顺序到数据库
  const persistProfilesOrder = useCallback(async (orderedIds: string[]) => {
    try {
      await window.ipcRenderer.db.updateProfilesOrder(orderedIds);
    } catch (err) {
      console.error('Failed to update profiles order:', err);
      addNotification(t('profiles.reorderFailed'), 'error');
      loadProfiles(); // 恢复原始顺序
      return;
    }
    // 顺序已保存成功；配置重建失败只记录日志，不误报排序失败
    try {
      await window.ipcRenderer.core.generateConfig();
    } catch (err) {
      console.error('Failed to regenerate config after reorder:', err);
    }
  }, [addNotification, t]);

  // 初始化拖拽排序（等待卡片网格渲染后绑定）
  useEffect(() => {
    sortableRef.current?.destroy();
    sortableRef.current = null;

    if (!gridRef.current || gridRef.current.children.length < 2) return;

    sortableRef.current = Sortable.create(gridRef.current, {
      animation: 200,
      handle: '.drag-handle',
      forceFallback: true,
      fallbackOnBody: true,
      fallbackTolerance: 3,
      ghostClass: 'sortable-ghost',
      chosenClass: 'sortable-chosen',
      dragClass: 'sortable-drag',
      onEnd: (evt) => {
        if (evt.oldIndex === evt.newIndex) return;
        const currentProfiles = profilesRef.current;
        const orderedVisibleIds = Array.from(gridRef.current?.children ?? [])
          .map((child) => (child as HTMLElement).dataset.id)
          .filter((id): id is string => Boolean(id));
        const profileMap = new Map(currentProfiles.map((profile) => [profile.id, profile]));
        const visibleIdSet = new Set(orderedVisibleIds);
        let visibleIndex = 0;
        const newProfiles = currentProfiles.map((profile) => {
          if (!visibleIdSet.has(profile.id)) return profile;
          const nextVisibleId = orderedVisibleIds[visibleIndex++];
          return profileMap.get(nextVisibleId) ?? profile;
        });

        setProfiles(newProfiles);
        persistProfilesOrder(newProfiles.map(p => p.id));
      },
    });

    return () => {
      sortableRef.current?.destroy();
      sortableRef.current = null;
    };
  }, [persistProfilesOrder, profiles.length, searchQuery]);

  // 统计信息
  const filteredProfiles = profiles.filter(p => !searchQuery.trim() || p.name.toLowerCase().includes(searchQuery.toLowerCase()) || (p.url && p.url.toLowerCase().includes(searchQuery.toLowerCase())));
  const trimmedEditName = editName.trim();
  const editNameConflict = !!editingProfile && trimmedEditName !== '' &&
    profiles.some(p => p.id !== editingProfile.id && p.name.trim() === trimmedEditName);
  const editNameMissing = !!editingProfile && trimmedEditName === '';

  const openNewRemote = () => {
    setEditingProfile({
      id: '__new_remote__',
      name: '',
      type: 'remote',
      url: '',
      path: '',
      last_update: '',
      updateInterval: 0,
    } as Profile);
    setEditName('');
    setEditUrl('');
    setEditInterval(0);
  };

  return (
    <div className="page-shell relative overflow-hidden profiles-page">
          {/* Notification - 使用 Portal 渲染到 body，避免被弹窗遮挡 */}
      <NotificationList notifications={notifications} onRemove={removeNotification} />

      <div className="page-header flex-wrap gap-3" style={{ WebkitAppRegion: 'drag' } as React.CSSProperties}>
        <div className="min-w-0 shrink-0" style={{ WebkitAppRegion: 'no-drag' } as React.CSSProperties}>
          <h1 className="page-title">{t('profiles.title')}</h1>
          <div className="flex items-center gap-3 mt-1.5">
            <span className={cn("profile-status-dot", !profiles.length && "profile-status-dot-inactive")} />
            <span className="text-[12px] text-[var(--app-text-tertiary)]">全部订阅参与分组</span>
            <span className="mx-0.5 h-3 w-px bg-[var(--app-stroke)]" />
            <span className="text-[11px] text-[var(--app-text-quaternary)]">{t('profiles.subscriptionCount')}</span>
            <Badge tone="accent" className="h-5 px-1.5 text-[10px]">{profiles.length}</Badge>
            {filteredProfiles.length !== profiles.length && (
              <span className="text-[11px] text-[var(--app-text-quaternary)]">
                {filteredProfiles.length} / {profiles.length}
              </span>
            )}
          </div>
        </div>

        <div className="flex items-center gap-2.5 flex-wrap" style={{ WebkitAppRegion: 'no-drag' } as React.CSSProperties}>
          <div className="profile-search-wrap">
            <Search className="w-3.5 h-3.5 absolute left-3 top-1/2 -translate-y-1/2 text-[var(--app-text-quaternary)] shrink-0 pointer-events-none" />
            <Input
              type="text"
              placeholder={t('profiles.search')}
              className="profile-search-input"
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
              onKeyDown={(e) => { if (e.key === 'Escape') setSearchQuery(''); }}
            />
            {searchQuery && (
              <button
                onClick={() => setSearchQuery('')}
                className="profile-search-clear"
              >
                <X className="w-3 h-3" />
              </button>
            )}
          </div>
          <button
            type="button"
            onClick={openNewRemote}
            className="profile-action-btn profile-action-btn--primary"
          >
            <Download className="w-4 h-4" />
            <span>{t('profiles.addRemote')}</span>
          </button>
          <button
            type="button"
            onClick={handleImportLocal}
            className="profile-action-btn profile-action-btn--secondary"
          >
            <Plus className="w-4 h-4" />
            <span>{t('profiles.importLocal')}</span>
          </button>
        </div>
      </div>

      <div className="page-content">
        <div className="flex-1 overflow-y-auto profile-grid-container">
          {profiles.length === 0 ? (
            <div className="profile-empty-state">
              <div className="profile-empty-icon">
                <Inbox className="w-6 h-6" />
              </div>
              <p className="profile-empty-title">{t('profiles.emptyTitle')}</p>
              <p className="profile-empty-desc">{t('profiles.emptyDesc')}</p>
              <div className="flex items-center gap-2.5 mt-4">
                <button
                  type="button"
                  onClick={openNewRemote}
                  className="profile-action-btn profile-action-btn--primary"
                >
                  <Download className="w-4 h-4" />
                  <span>{t('profiles.addRemote')}</span>
                </button>
                <button
                  type="button"
                  onClick={handleImportLocal}
                  className="profile-action-btn profile-action-btn--secondary"
                >
                  <Plus className="w-4 h-4" />
                  <span>{t('profiles.importLocal')}</span>
                </button>
              </div>
            </div>
          ) : (
            <div ref={gridRef} className="profile-grid-inner">
              {filteredProfiles.map((profile) => {
                const userinfo = profile.subscriptionUserinfo;
                const used = userinfo ? userinfo.upload + userinfo.download : 0;
                const total = userinfo?.total ?? 0;
                const percent = total > 0 ? Math.min(100, (used / total) * 100) : 0;
                const subText = profile.type === 'remote'
                  ? getProfileHost(profile.url)
                  : getProfileFileName(profile.path);
                return (
                <Card
                  key={profile.id}
                  data-id={profile.id}
                  className="profile-card flex flex-col relative overflow-hidden"
                >
                  <div className="profile-card-inner">
                    {/* 卡片头部 */}
                    <div className="profile-card-header">
                      <div className="flex items-center gap-2.5 min-w-0 flex-1">
                        {/* 拖拽手柄 */}
                        <div className="drag-handle sortable-handle profile-drag-handle cursor-grab active:cursor-grabbing">
                          <GripVertical className="w-4 h-4" />
                        </div>
                        <div className={cn(
                          "profile-type-icon",
                          profile.type === 'remote' ? "profile-type-icon--remote" : "profile-type-icon--local"
                        )}>
                          {profile.type === 'remote'
                            ? <Globe className="w-4 h-4" />
                            : <FileText className="w-4 h-4" />}
                        </div>
                        <div className="profile-title-wrap">
                          <h3 className="profile-card-title" title={profile.name}>{profile.name}</h3>
                          {subText && (
                            <div className="profile-card-sub" title={subText}>{subText}</div>
                          )}
                        </div>
                      </div>
                      <div className="flex items-center shrink-0">
                        <button
                          type="button"
                          className="profile-more-btn relative z-50"
                          ref={(el) => { dropdownButtonRefs.current[profile.id] = el as HTMLButtonElement | null; }}
                          onClick={(e) => handleOpenDropdown(e, profile.id)}
                          aria-label={t('profiles.edit')}
                        >
                          <MoreVertical className="w-4 h-4" />
                        </button>
                      </div>

                      {/* Dropdown Menu */}
                      {openDropdownId === profile.id && (
                        <RowDropdown
                          position={dropdownPosition}
                          items={[
                            {
                              key: 'edit',
                              label: t('profiles.edit'),
                              icon: <Edit2 />,
                              onClick: () => {
                                setOpenDropdownId(null);
                                openEditDetails(profile);
                              },
                            },
                            {
                              key: 'view',
                              label: t('profiles.view'),
                              icon: <FileText />,
                              onClick: () => {
                                setOpenDropdownId(null);
                                openEditContent(profile);
                              },
                            },
                            {
                              key: 'nodes',
                              label: t('profiles.viewNodes'),
                              icon: <Activity />,
                              onClick: () => {
                                setOpenDropdownId(null);
                                setViewingNodesProfile(profile);
                              },
                            },
                            {
                              key: 'delete',
                              label: t('profiles.delete'),
                              icon: <Trash2 />,
                              tone: 'danger',
                              dividerBefore: true,
                              onClick: () => {
                                setOpenDropdownId(null);
                                handleDelete(profile.id);
                              },
                            },
                          ]}
                        />
                      )}
                    </div>

                    {/* 卡片信息区域 */}
                    <div className="profile-card-body">
                      {/* 节点数 & 更新间隔 */}
                      <div className="profile-stat-row">
                        <button
                          type="button"
                          className="profile-stat-chip profile-stat-chip--clickable"
                          onClick={() => setViewingNodesProfile(profile)}
                          title={t('profiles.viewNodes')}
                        >
                          <Activity className="w-3 h-3" />
                          <strong>{nodeCounts[profile.id] ?? 0}</strong>
                          <span>{t('profiles.nodes')}</span>
                        </button>
                        {profile.type === 'remote' && profile.updateInterval ? (
                          <div className="profile-stat-chip">
                            <Clock className="w-3 h-3" />
                            <span>{formatInterval(profile.updateInterval, t)}</span>
                          </div>
                        ) : null}
                      </div>

                      {/* 流量信息 */}
                      {userinfo ? (
                        <div
                          className="profile-usage-block"
                          title={`${t('profiles.used')} ${formatBytes(used)} / ${t('profiles.total')} ${formatBytes(total)} · ${formatExpire(userinfo.expire, t)}`}
                        >
                          <div className="profile-usage-header">
                            <span>{t('profiles.used')} {formatBytes(used)} / {t('profiles.total')} {formatBytes(total)}</span>
                            <span className="profile-usage-percent">{percent.toFixed(total > 0 ? 1 : 0)}%</span>
                          </div>
                          <div className="profile-usage-bar">
                            <div
                              className="profile-usage-bar-fill"
                              style={{ width: `${percent}%` }}
                            />
                          </div>
                          <div className="profile-usage-meta">
                            <span className="profile-usage-expire">
                              <CalendarClock className="w-3 h-3" />
                              {formatExpire(userinfo.expire, t)}
                            </span>
                          </div>
                        </div>
                      ) : (
                        (profile.url || profile.path) && (
                          <div className="profile-source-line" title={profile.url || profile.path}>
                            {profile.type === 'remote'
                              ? <Globe className="w-3 h-3" />
                              : <FileText className="w-3 h-3" />}
                            <span>{profile.url || profile.path}</span>
                          </div>
                        )
                      )}
                    </div>

                    {/* 分隔线 */}
                    <div className="profile-card-divider" />

                    {/* 卡片底部 */}
                    <div className="profile-card-footer">
                      <div className="profile-update-time">
                        <History className="w-3 h-3" />
                        <span>{t('profiles.lastUpdate')}: {profile.last_update ? formatRelativeTime(profile.last_update) : t('profiles.never')}</span>
                      </div>
                      {profile.url && (
                        <button
                          type="button"
                          className="profile-update-btn"
                          onClick={(e) => handleUpdate(e, profile.id)}
                          disabled={updatingId !== null}
                          title={t('profiles.update')}
                        >
                          {updatingId === profile.id ? (
                            <Loader2 className="w-3.5 h-3.5 animate-spin" />
                          ) : (
                            <RefreshCw className="w-3.5 h-3.5" />
                          )}
                        </button>
                      )}
                    </div>
                  </div>
                </Card>
                );
              })}
            </div>
          )}
        </div>
      </div>

      {/* Confirm Dialog */}
      <ConfirmDialog />

      {/* Edit Details Modal */}
      {createPortal(
        <AnimatePresence>
          {editingProfile && (
          <div className="fixed inset-0 z-[200] flex items-center justify-center">
            <motion.div
              initial={{ opacity: 0 }}
              animate={{ opacity: 1 }}
              exit={{ opacity: 0 }}
              className="absolute inset-0 z-0 profile-modal-backdrop"
              onClick={() => setEditingProfile(null)}
            />
            <motion.div
              initial={{ opacity: 0, scale: 0.95, y: 10 }}
              animate={{ opacity: 1, scale: 1, y: 0 }}
              exit={{ opacity: 0, scale: 0.95, y: 10 }}
              className="profile-modal-shell relative z-10 w-full max-w-md rounded-[20px] overflow-hidden"
              style={{ WebkitAppRegion: 'no-drag' } as React.CSSProperties}
              onClick={e => e.stopPropagation()}
            >
              <div className="profile-modal flex flex-col overflow-hidden rounded-[20px]">
              <div className="profile-modal-header flex shrink-0 items-center justify-between px-6 py-4">
                <h2 className="text-[15px] font-semibold text-[var(--app-text)]">
                  {editingProfile.id === '__new_remote__' ? t('profiles.addRemote') : t('profiles.editProfile')}
                </h2>
                <button
                  type="button"
                  onClick={() => setEditingProfile(null)}
                  className="inline-flex h-8 w-8 items-center justify-center rounded-lg text-[var(--app-text-tertiary)] hover:bg-[var(--app-hover)] hover:text-[var(--app-text)] transition-colors -mr-2"
                  aria-label={t('common.close')}
                >
                  <X className="w-4 h-4" />
                </button>
              </div>

              <div className="p-6 space-y-4">
                <div className="space-y-1.5">
                  <label className="text-[12px] font-medium text-[var(--app-text-secondary)] pl-1">{t('profiles.profileName')}</label>
                  <Input
                    value={editName}
                    onChange={e => setEditName(e.target.value)}
                    placeholder={t('profiles.profileName')}
                    className="profile-modal-input"
                  />
                  {editNameConflict ? (
                    <div className="text-[11px] text-[var(--app-danger)] pl-1">{t('profiles.nameDuplicate')}</div>
                  ) : editNameMissing ? (
                    <div className="text-[11px] text-[var(--app-text-tertiary)] pl-1">{t('profiles.nameRequired')}</div>
                  ) : null}
                </div>

                {editingProfile.type === 'remote' && (
                  <>
                    <div className="space-y-1.5">
                      <label className="text-[12px] font-medium text-[var(--app-text-secondary)] pl-1">{t('profiles.subscriptionUrlLabel')}</label>
                      <Input
                        value={editUrl}
                        onChange={e => setEditUrl(e.target.value)}
                        placeholder="https://..."
                        className="profile-modal-input"
                      />
                    </div>
                    <div className="space-y-1.5">
                      <label className="text-[12px] font-medium text-[var(--app-text-secondary)] pl-1">
                        {t('profiles.updateInterval')}
                        <span className="text-[var(--app-text-tertiary)] font-normal ml-1">{t('profiles.updateIntervalHint')}</span>
                      </label>
                      <Input
                        type="number"
                        value={editInterval}
                        onChange={e => setEditInterval(Number(e.target.value))}
                        placeholder="86400"
                        min={0}
                        className="profile-modal-input"
                      />
                      <div className="text-[11px] text-[var(--app-text-quaternary)]">
                        {t('profiles.commonIntervals')}
                      </div>
                    </div>
                  </>
                )}
              </div>

              <div className="profile-modal-footer flex items-center justify-end gap-2 px-6 py-4">
                <Button variant="ghost" onClick={() => setEditingProfile(null)}>
                  {t('common.cancel')}
                </Button>
                <Button variant="primary" onClick={handleSaveDetails} disabled={(editingProfile.type === 'remote' && !editUrl.trim()) || editNameConflict || editNameMissing}>
                  {editingProfile.id === '__new_remote__' ? t('profiles.addRemote') : t('common.save')}
                </Button>
              </div>
              </div>
            </motion.div>
          </div>
          )}
        </AnimatePresence>,
        document.body
      )}

      {/* Edit Content Modal */}
      <ViewConfigModal
        open={!!editingContentProfile}
        onClose={closeContentModal}
        title={editingContentProfile ? `${t('profiles.viewConfig')} - ${editingContentProfile.name}` : t('profiles.viewConfig')}
        content={editContent}
        loading={contentLoading}
      />

      {/* 订阅节点列表弹窗 */}
      <ProfileNodesModal
        open={!!viewingNodesProfile}
        profileId={viewingNodesProfile?.id ?? ''}
        profileName={viewingNodesProfile?.name ?? ''}
        onClose={() => setViewingNodesProfile(null)}
      />


    </div>
  );
}

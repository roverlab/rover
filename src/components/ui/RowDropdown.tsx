import React from 'react';
import { createPortal } from 'react-dom';
import { motion } from 'framer-motion';

export interface RowDropdownItem {
    key: string;
    label: string;
    icon?: React.ReactNode;
    onClick: () => void;
    tone?: 'default' | 'danger';
    dividerBefore?: boolean;
}

interface RowDropdownProps {
    position: { top: number; left: number };
    items: RowDropdownItem[];
    menuWidth?: number;
}

/**
 * 统一的行操作下拉菜单（策略 / DNS 策略 / 规则集共用）
 * 宽度默认 144px，与 useDropdownPosition 的 menuWidth 保持一致
 */
export function RowDropdown({ position, items, menuWidth = 144 }: RowDropdownProps) {
    return createPortal(
        <motion.div
            initial={{ opacity: 0, scale: 0.96, y: -4 }}
            animate={{ opacity: 1, scale: 1, y: 0 }}
            transition={{ duration: 0.14 }}
            className="dropdown-menu fixed z-[200] flex flex-col overflow-hidden rounded-[12px] border border-[var(--app-stroke)] bg-[var(--app-panel)] p-1 shadow-[0_12px_28px_rgba(15,23,42,0.14)] dark:shadow-[0_14px_30px_rgba(0,0,0,0.42)]"
            style={{ top: position.top, left: position.left, width: menuWidth }}
            onClick={(e) => e.stopPropagation()}
        >
            {items.map((item) => (
                <React.Fragment key={item.key}>
                    {item.dividerBefore && (
                        <div className="mx-1.5 my-1 h-px bg-[var(--app-divider)]" />
                    )}
                    <button
                        type="button"
                        className={
                            item.tone === 'danger'
                                ? 'flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-left text-[12px] font-medium text-[var(--app-danger)] transition-colors hover:bg-[var(--app-danger-soft)]'
                                : 'flex w-full items-center gap-2 rounded-[8px] px-2.5 py-1.5 text-left text-[12px] font-medium text-[var(--app-text-secondary)] transition-colors hover:bg-[var(--app-hover)] hover:text-[var(--app-text)]'
                        }
                        onClick={item.onClick}
                    >
                        {item.icon && (
                            <span className="inline-flex h-3.5 w-3.5 shrink-0 items-center justify-center [&>svg]:h-3.5 [&>svg]:w-3.5">
                                {item.icon}
                            </span>
                        )}
                        <span className="truncate">{item.label}</span>
                    </button>
                </React.Fragment>
            ))}
        </motion.div>,
        document.body
    );
}

import React from 'react';

interface EmptyStateCardProps {
    icon: React.ReactNode;
    title: string;
    description?: string;
    children?: React.ReactNode;
}

/**
 * 列表页统一空状态卡片（策略 / DNS 策略 / 规则集共用）
 */
export function EmptyStateCard({ icon, title, description, children }: EmptyStateCardProps) {
    return (
        <div className="policy-empty-card">
            <div className="policy-empty-icon">{icon}</div>
            <h2 className="policy-empty-title">{title}</h2>
            {description && <p className="policy-empty-desc">{description}</p>}
            {children && <div className="policy-empty-actions">{children}</div>}
        </div>
    );
}

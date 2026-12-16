import React from 'react';
import { useTranslation } from 'react-i18next';
import { Eye, Edit2, Trash2 } from 'lucide-react';
import type { DnsPolicy } from '../../types/dns-policy';
import { RowDropdown } from '../../components/ui/RowDropdown';

interface DnsPolicyRowDropdownProps {
    policy: DnsPolicy;
    position: { top: number; left: number };
    onViewDetail: (policy: DnsPolicy) => void;
    onEdit: (policy: DnsPolicy) => void;
    onDelete: (id: string, name: string) => void;
}

export function DnsPolicyRowDropdown({
    policy,
    position,
    onViewDetail,
    onEdit,
    onDelete,
}: DnsPolicyRowDropdownProps) {
    const { t } = useTranslation();
    return (
        <RowDropdown
            position={position}
            items={[
                {
                    key: 'view',
                    label: t('policies.rowViewDetail'),
                    icon: <Eye />,
                    onClick: () => onViewDetail(policy),
                },
                {
                    key: 'edit',
                    label: t('policies.rowEdit'),
                    icon: <Edit2 />,
                    onClick: () => onEdit(policy),
                },
                {
                    key: 'delete',
                    label: t('policies.rowDelete'),
                    icon: <Trash2 />,
                    tone: 'danger',
                    dividerBefore: true,
                    onClick: () => onDelete(policy.id, policy.name),
                },
            ]}
        />
    );
}

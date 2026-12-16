import React from 'react';
import { useTranslation } from 'react-i18next';
import { Eye, Edit2, Trash2 } from 'lucide-react';
import type { Policy } from '../../types/policy';
import { RowDropdown } from '../../components/ui/RowDropdown';

interface PolicyRowDropdownProps {
    policy: Policy;
    position: { top: number; left: number };
    onViewDetail: (policy: Policy) => void;
    onEdit: (policy: Policy) => void;
    onDelete: (id: string, name: string) => void;
}

export function PolicyRowDropdown({
    policy,
    position,
    onViewDetail,
    onEdit,
    onDelete,
}: PolicyRowDropdownProps) {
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

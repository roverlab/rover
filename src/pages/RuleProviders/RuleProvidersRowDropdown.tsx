import React from 'react';
import { useTranslation } from 'react-i18next';
import { Eye, Edit2, Trash2 } from 'lucide-react';
import type { RuleProvider } from '../../types/rule-providers';
import { RowDropdown } from '../../components/ui/RowDropdown';

interface RuleProviderRowDropdownProps {
    provider: RuleProvider;
    position: { top: number; left: number };
    onView: (provider: RuleProvider) => void;
    onEdit: (provider: RuleProvider) => void;
    onDelete: (id: string) => void;
}

export function RuleProviderRowDropdown({
    provider,
    position,
    onView,
    onEdit,
    onDelete,
}: RuleProviderRowDropdownProps) {
    const { t } = useTranslation();
    return (
        <RowDropdown
            position={position}
            items={[
                {
                    key: 'view',
                    label: t('ruleProviders.view'),
                    icon: <Eye />,
                    onClick: () => onView(provider),
                },
                {
                    key: 'edit',
                    label: t('ruleProviders.edit'),
                    icon: <Edit2 />,
                    onClick: () => onEdit(provider),
                },
                {
                    key: 'delete',
                    label: t('ruleProviders.delete'),
                    icon: <Trash2 />,
                    tone: 'danger',
                    dividerBefore: true,
                    onClick: () => onDelete(provider.id),
                },
            ]}
        />
    );
}

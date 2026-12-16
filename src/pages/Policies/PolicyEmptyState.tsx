import React from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '../../components/ui/Button';
import { EmptyStateCard } from '../../components/EmptyStateCard';
import { Plus, Download, Sparkles } from 'lucide-react';

interface PolicyEmptyStateProps {
    onAdd: () => void;
    onImportTemplate: () => void;
}

export function PolicyEmptyState({ onAdd, onImportTemplate }: PolicyEmptyStateProps) {
    const { t } = useTranslation();

    return (
        <EmptyStateCard
            icon={<Sparkles />}
            title={t('policies.emptyState.title')}
            description={t('policies.emptyState.description')}
        >
            <Button
                variant="secondary"
                size="sm"
                className="h-[34px] rounded-[10px] px-3 text-[12px]"
                onClick={onImportTemplate}
            >
                <Download className="w-3.5 h-3.5" />
                {t('policies.emptyState.importFromTemplate')}
            </Button>
            <Button variant="primary" size="sm" className="policy-add-btn" onClick={onAdd}>
                <Plus className="w-3.5 h-3.5" />
                {t('policies.emptyState.createPolicy')}
            </Button>
        </EmptyStateCard>
    );
}

import React from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '../../components/ui/Button';
import { EmptyStateCard } from '../../components/EmptyStateCard';
import { Plus, Sparkles } from 'lucide-react';

interface DnsPolicyEmptyStateProps {
    onAdd: () => void;
}

export function DnsPolicyEmptyState({ onAdd }: DnsPolicyEmptyStateProps) {
    const { t } = useTranslation();

    return (
        <EmptyStateCard
            icon={<Sparkles />}
            title={t('dnsPolicies.emptyTitle')}
            description={t('dnsPolicies.emptyDesc')}
        >
            <Button variant="primary" size="sm" className="policy-add-btn" onClick={onAdd}>
                <Plus className="w-3.5 h-3.5" />
                {t('dnsPolicies.createPolicy')}
            </Button>
        </EmptyStateCard>
    );
}

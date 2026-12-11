import React, { useCallback, useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { useAuth } from '../hooks/useAuth';
import api from '../services/api';
import type { AdminReport } from '../types';

type ReportStatusFilter = 'pending' | 'resolved' | 'dismissed' | 'all';
type ReviewStatus = 'resolved' | 'dismissed';
type ReviewAction = 'none' | 'hide_artwork' | 'delete_comment';

const AdminReports = () => {
  const { currentUser } = useAuth();
  const [statusFilter, setStatusFilter] = useState<ReportStatusFilter>('pending');
  const [reports, setReports] = useState<AdminReport[]>([]);
  const [actions, setActions] = useState<Record<string, ReviewAction>>({});
  const [reviewStatuses, setReviewStatuses] = useState<Record<string, ReviewStatus>>({});
  const [notes, setNotes] = useState<Record<string, string>>({});
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [savingId, setSavingId] = useState('');

  const loadReports = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const result = await api.getAdminReports(statusFilter);
      setReports(result.reports || []);
    } catch (requestError: unknown) {
      const message = (requestError as { response?: { data?: { error?: string } } })?.response?.data?.error;
      setError(message || 'Could not load reports.');
    } finally {
      setLoading(false);
    }
  }, [statusFilter]);

  useEffect(() => {
    if (currentUser?.isAdmin) void loadReports();
    else setLoading(false);
  }, [currentUser?.isAdmin, loadReports]);

  const reviewReport = async (report: AdminReport) => {
    const status = reviewStatuses[report.id] || 'resolved';
    const action = actions[report.id] || 'none';
    setSavingId(report.id);
    setError('');
    try {
      await api.reviewAdminReport(report.id, {
        status,
        action: status === 'dismissed' ? 'none' : action,
        reviewNote: notes[report.id] || '',
      });
      await loadReports();
    } catch (requestError: unknown) {
      const message = (requestError as { response?: { data?: { error?: string } } })?.response?.data?.error;
      setError(message || 'Could not save this review.');
    } finally {
      setSavingId('');
    }
  };

  if (!currentUser?.isAdmin) {
    return (
      <main className="max-w-3xl mx-auto px-4 py-12">
        <h1 className="text-2xl font-bold text-gray-900 dark:text-white">Admin access required</h1>
      </main>
    );
  }

  return (
    <main className="max-w-5xl mx-auto px-4 py-8">
      <div className="flex flex-wrap items-center justify-between gap-4 mb-6">
        <div>
          <h1 className="text-3xl font-bold text-gray-900 dark:text-white">Report review</h1>
          <p className="mt-1 text-gray-600 dark:text-gray-400">Review user reports and take supported moderation actions.</p>
        </div>
        <select
          value={statusFilter}
          onChange={(event) => setStatusFilter(event.target.value as ReportStatusFilter)}
          className="rounded-lg border border-gray-300 dark:border-gray-600 bg-white dark:bg-gray-800 px-3 py-2"
          aria-label="Filter reports by status"
        >
          <option value="pending">Pending</option>
          <option value="resolved">Resolved</option>
          <option value="dismissed">Dismissed</option>
          <option value="all">All reports</option>
        </select>
      </div>

      {error && <p role="alert" className="mb-4 rounded-lg bg-red-50 p-3 text-red-700 dark:bg-red-900/30 dark:text-red-300">{error}</p>}
      {loading ? (
        <p className="text-gray-600 dark:text-gray-400">Loading reports...</p>
      ) : reports.length === 0 ? (
        <p className="rounded-xl border border-gray-200 dark:border-gray-700 p-6 text-gray-600 dark:text-gray-400">No reports in this view.</p>
      ) : (
        <div className="space-y-4">
          {reports.map((report) => (
            <article key={report.id} className="rounded-xl border border-gray-200 dark:border-gray-700 bg-white dark:bg-gray-800 p-5">
              <div className="flex flex-wrap justify-between gap-2">
                <div>
                  <h2 className="font-semibold text-gray-900 dark:text-white">
                    {report.targetType} report: {report.reason}
                  </h2>
                  <p className="mt-1 text-sm text-gray-600 dark:text-gray-400">
                    Reported by {report.reporterUsername || report.reporterId} · {new Date(report.createdAt).toLocaleString()}
                  </p>
                </div>
                <span className="h-fit rounded-full bg-gray-100 dark:bg-gray-700 px-3 py-1 text-xs capitalize">{report.status || 'pending'}</span>
              </div>

              <p className="mt-4 whitespace-pre-wrap break-words text-gray-800 dark:text-gray-200">{report.targetContent}</p>
              {report.targetUrl && (
                <Link to={report.targetUrl} className="mt-2 inline-block text-sm text-indigo-600 dark:text-indigo-400 hover:underline">
                  View reported item
                </Link>
              )}
              {report.details && <p className="mt-3 whitespace-pre-wrap text-sm text-gray-600 dark:text-gray-400">Details: {report.details}</p>}
              {report.reviewNote && <p className="mt-3 text-sm text-gray-600 dark:text-gray-400">Review note: {report.reviewNote}</p>}

              {report.status !== 'resolved' && report.status !== 'dismissed' && (
                <div className="mt-5 grid gap-3 md:grid-cols-[1fr_1fr_2fr_auto]">
                  <select
                    value={reviewStatuses[report.id] || 'resolved'}
                    onChange={(event) => setReviewStatuses({ ...reviewStatuses, [report.id]: event.target.value as ReviewStatus })}
                    className="rounded-lg border border-gray-300 dark:border-gray-600 bg-white dark:bg-gray-800 px-3 py-2"
                    aria-label="Review outcome"
                  >
                    <option value="resolved">Resolve</option>
                    <option value="dismissed">Dismiss</option>
                  </select>
                  <select
                    value={actions[report.id] || 'none'}
                    onChange={(event) => setActions({ ...actions, [report.id]: event.target.value as ReviewAction })}
                    disabled={(reviewStatuses[report.id] || 'resolved') === 'dismissed'}
                    className="rounded-lg border border-gray-300 dark:border-gray-600 bg-white dark:bg-gray-800 px-3 py-2 disabled:opacity-50"
                    aria-label="Moderation action"
                  >
                    <option value="none">No content action</option>
                    {report.targetType === 'artwork' && <option value="hide_artwork">Hide artwork</option>}
                    {report.targetType === 'comment' && <option value="delete_comment">Delete comment and replies</option>}
                  </select>
                  <input
                    value={notes[report.id] || ''}
                    onChange={(event) => setNotes({ ...notes, [report.id]: event.target.value })}
                    maxLength={2000}
                    placeholder="Reviewer note (optional)"
                    aria-label="Reviewer note"
                    className="rounded-lg border border-gray-300 dark:border-gray-600 bg-white dark:bg-gray-800 px-3 py-2"
                  />
                  <button
                    type="button"
                    onClick={() => void reviewReport(report)}
                    disabled={savingId === report.id}
                    className="rounded-lg bg-indigo-600 px-4 py-2 font-medium text-white hover:bg-indigo-700 disabled:opacity-50"
                  >
                    {savingId === report.id ? 'Saving...' : 'Save review'}
                  </button>
                </div>
              )}
              {(report.status === 'resolved' || report.status === 'dismissed') && report.action && report.action !== 'none' && (
                <p className="mt-3 text-sm text-gray-600 dark:text-gray-400">Action taken: {report.action.replace('_', ' ')}</p>
              )}
            </article>
          ))}
        </div>
      )}
    </main>
  );
};

export default AdminReports;

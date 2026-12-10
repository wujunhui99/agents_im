import { createApiClient, type ApiClient } from './client';

/** 产品名「朋友动态」；moments 只是代码内部名。 */

export type MomentAuthor = {
  user_id: string;
  display_name: string;
  name?: string;
  avatar_media_id?: string;
  avatar_url?: string;
};

export type MomentImage = {
  media_id: string;
  url: string;
  expires_at?: number;
};

export type MomentComment = {
  comment_id: string;
  author: MomentAuthor;
  content: string;
  created_at: string;
};

export type MomentVisibility = 'public' | 'friends' | 'private';

export type Moment = {
  moment_id: string;
  author: MomentAuthor;
  content: string;
  visibility: MomentVisibility;
  images: MomentImage[];
  like_count: number;
  comment_count: number;
  liked: boolean;
  can_delete: boolean;
  comments: MomentComment[];
  created_at: string;
  updated_at: string;
};

export type ListMomentsData = {
  moments: Moment[];
  next_cursor: string;
  has_more: boolean;
};

export type MomentData = { moment: Moment };

export type CreateMomentRequest = {
  content: string;
  visibility: MomentVisibility;
  media_ids?: string[];
};

export type DeleteMomentData = { deleted: boolean };

export type MomentLikeData = { liked: boolean; like_count: number };

export type CreateCommentData = { comment: MomentComment; comment_count: number };

export type ListMomentsOptions = {
  cursor?: string;
  limit?: number;
};

export type MomentsApi = {
  listMoments: (options?: ListMomentsOptions) => Promise<ListMomentsData>;
  createMoment: (request: CreateMomentRequest) => Promise<MomentData>;
  getMoment: (momentId: string) => Promise<MomentData>;
  deleteMoment: (momentId: string) => Promise<DeleteMomentData>;
  likeMoment: (momentId: string) => Promise<MomentLikeData>;
  unlikeMoment: (momentId: string) => Promise<MomentLikeData>;
  createComment: (momentId: string, content: string) => Promise<CreateCommentData>;
};

export function createMomentsApi(api: ApiClient = createApiClient()): MomentsApi {
  return {
    listMoments(options) {
      const params = new URLSearchParams();
      if (options?.cursor) {
        params.set('cursor', options.cursor);
      }
      if (options?.limit) {
        params.set('limit', String(options.limit));
      }
      const query = params.toString();
      return api.get<ListMomentsData>(`/api/moments${query ? `?${query}` : ''}`);
    },
    createMoment(request) {
      return api.post<MomentData>('/api/moments', request);
    },
    getMoment(momentId) {
      return api.get<MomentData>(`/api/moments/${encodeURIComponent(momentId)}`);
    },
    deleteMoment(momentId) {
      return api.delete<DeleteMomentData>(`/api/moments/${encodeURIComponent(momentId)}`);
    },
    likeMoment(momentId) {
      return api.post<MomentLikeData>(`/api/moments/${encodeURIComponent(momentId)}/likes`);
    },
    unlikeMoment(momentId) {
      return api.delete<MomentLikeData>(`/api/moments/${encodeURIComponent(momentId)}/likes`);
    },
    createComment(momentId, content) {
      return api.post<CreateCommentData>(`/api/moments/${encodeURIComponent(momentId)}/comments`, { content });
    },
  };
}

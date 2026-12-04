import * as $protobuf from "protobufjs";
/** Namespace ws. */
export namespace ws {

    /** Namespace v1. */
    namespace v1 {

        /** Properties of a ClientFrame. */
        interface IClientFrame {

            /** ClientFrame requestId */
            requestId?: (string|null);

            /** ClientFrame traceId */
            traceId?: (string|null);

            /** ClientFrame heartbeat */
            heartbeat?: (ws.v1.IHeartbeat|null);

            /** ClientFrame sendMessage */
            sendMessage?: (ws.v1.ISendMessageCommand|null);

            /** ClientFrame pullMessages */
            pullMessages?: (ws.v1.IPullMessagesCommand|null);

            /** ClientFrame getConversationSeqs */
            getConversationSeqs?: (ws.v1.IGetConversationSeqsCommand|null);

            /** ClientFrame markConversationRead */
            markConversationRead?: (ws.v1.IMarkConversationReadCommand|null);

            /** ClientFrame raw */
            raw?: (ws.v1.IRawCommand|null);
        }

        /** Represents a ClientFrame. */
        class ClientFrame implements IClientFrame {

            /**
             * Constructs a new ClientFrame.
             * @param [properties] Properties to set
             */
            constructor(properties?: ws.v1.IClientFrame);

            /** ClientFrame requestId. */
            public requestId: string;

            /** ClientFrame traceId. */
            public traceId: string;

            /** ClientFrame heartbeat. */
            public heartbeat?: (ws.v1.IHeartbeat|null);

            /** ClientFrame sendMessage. */
            public sendMessage?: (ws.v1.ISendMessageCommand|null);

            /** ClientFrame pullMessages. */
            public pullMessages?: (ws.v1.IPullMessagesCommand|null);

            /** ClientFrame getConversationSeqs. */
            public getConversationSeqs?: (ws.v1.IGetConversationSeqsCommand|null);

            /** ClientFrame markConversationRead. */
            public markConversationRead?: (ws.v1.IMarkConversationReadCommand|null);

            /** ClientFrame raw. */
            public raw?: (ws.v1.IRawCommand|null);

            /** ClientFrame command. */
            public command?: ("heartbeat"|"sendMessage"|"pullMessages"|"getConversationSeqs"|"markConversationRead"|"raw");

            /**
             * Creates a new ClientFrame instance using the specified properties.
             * @param [properties] Properties to set
             * @returns ClientFrame instance
             */
            public static create(properties?: ws.v1.IClientFrame): ws.v1.ClientFrame;

            /**
             * Encodes the specified ClientFrame message. Does not implicitly {@link ws.v1.ClientFrame.verify|verify} messages.
             * @param message ClientFrame message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            public static encode(message: ws.v1.IClientFrame, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes a ClientFrame message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns ClientFrame
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            public static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): ws.v1.ClientFrame;

            /**
             * Gets the default type url for ClientFrame
             * @param [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns The default type url
             */
            public static getTypeUrl(typeUrlPrefix?: string): string;
        }

        /** Properties of a Heartbeat. */
        interface IHeartbeat {
        }

        /** Represents a Heartbeat. */
        class Heartbeat implements IHeartbeat {

            /**
             * Constructs a new Heartbeat.
             * @param [properties] Properties to set
             */
            constructor(properties?: ws.v1.IHeartbeat);

            /**
             * Creates a new Heartbeat instance using the specified properties.
             * @param [properties] Properties to set
             * @returns Heartbeat instance
             */
            public static create(properties?: ws.v1.IHeartbeat): ws.v1.Heartbeat;

            /**
             * Encodes the specified Heartbeat message. Does not implicitly {@link ws.v1.Heartbeat.verify|verify} messages.
             * @param message Heartbeat message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            public static encode(message: ws.v1.IHeartbeat, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes a Heartbeat message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns Heartbeat
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            public static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): ws.v1.Heartbeat;

            /**
             * Gets the default type url for Heartbeat
             * @param [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns The default type url
             */
            public static getTypeUrl(typeUrlPrefix?: string): string;
        }

        /** Properties of a SendMessageCommand. */
        interface ISendMessageCommand {

            /** SendMessageCommand chatType */
            chatType?: (string|null);

            /** SendMessageCommand receiverId */
            receiverId?: (string|null);

            /** SendMessageCommand groupId */
            groupId?: (string|null);

            /** SendMessageCommand clientMsgId */
            clientMsgId?: (string|null);

            /** SendMessageCommand contentType */
            contentType?: (string|null);

            /** SendMessageCommand content */
            content?: (string|null);
        }

        /** Represents a SendMessageCommand. */
        class SendMessageCommand implements ISendMessageCommand {

            /**
             * Constructs a new SendMessageCommand.
             * @param [properties] Properties to set
             */
            constructor(properties?: ws.v1.ISendMessageCommand);

            /** SendMessageCommand chatType. */
            public chatType: string;

            /** SendMessageCommand receiverId. */
            public receiverId: string;

            /** SendMessageCommand groupId. */
            public groupId: string;

            /** SendMessageCommand clientMsgId. */
            public clientMsgId: string;

            /** SendMessageCommand contentType. */
            public contentType: string;

            /** SendMessageCommand content. */
            public content: string;

            /**
             * Creates a new SendMessageCommand instance using the specified properties.
             * @param [properties] Properties to set
             * @returns SendMessageCommand instance
             */
            public static create(properties?: ws.v1.ISendMessageCommand): ws.v1.SendMessageCommand;

            /**
             * Encodes the specified SendMessageCommand message. Does not implicitly {@link ws.v1.SendMessageCommand.verify|verify} messages.
             * @param message SendMessageCommand message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            public static encode(message: ws.v1.ISendMessageCommand, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes a SendMessageCommand message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns SendMessageCommand
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            public static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): ws.v1.SendMessageCommand;

            /**
             * Gets the default type url for SendMessageCommand
             * @param [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns The default type url
             */
            public static getTypeUrl(typeUrlPrefix?: string): string;
        }

        /** Properties of a PullMessagesCommand. */
        interface IPullMessagesCommand {

            /** PullMessagesCommand conversationId */
            conversationId?: (string|null);

            /** PullMessagesCommand fromSeq */
            fromSeq?: (number|null);

            /** PullMessagesCommand toSeq */
            toSeq?: (number|null);

            /** PullMessagesCommand limit */
            limit?: (number|null);

            /** PullMessagesCommand order */
            order?: (string|null);
        }

        /** Represents a PullMessagesCommand. */
        class PullMessagesCommand implements IPullMessagesCommand {

            /**
             * Constructs a new PullMessagesCommand.
             * @param [properties] Properties to set
             */
            constructor(properties?: ws.v1.IPullMessagesCommand);

            /** PullMessagesCommand conversationId. */
            public conversationId: string;

            /** PullMessagesCommand fromSeq. */
            public fromSeq: number;

            /** PullMessagesCommand toSeq. */
            public toSeq: number;

            /** PullMessagesCommand limit. */
            public limit: number;

            /** PullMessagesCommand order. */
            public order: string;

            /**
             * Creates a new PullMessagesCommand instance using the specified properties.
             * @param [properties] Properties to set
             * @returns PullMessagesCommand instance
             */
            public static create(properties?: ws.v1.IPullMessagesCommand): ws.v1.PullMessagesCommand;

            /**
             * Encodes the specified PullMessagesCommand message. Does not implicitly {@link ws.v1.PullMessagesCommand.verify|verify} messages.
             * @param message PullMessagesCommand message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            public static encode(message: ws.v1.IPullMessagesCommand, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes a PullMessagesCommand message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns PullMessagesCommand
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            public static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): ws.v1.PullMessagesCommand;

            /**
             * Gets the default type url for PullMessagesCommand
             * @param [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns The default type url
             */
            public static getTypeUrl(typeUrlPrefix?: string): string;
        }

        /** Properties of a GetConversationSeqsCommand. */
        interface IGetConversationSeqsCommand {

            /** GetConversationSeqsCommand conversationIds */
            conversationIds?: (string[]|null);
        }

        /** Represents a GetConversationSeqsCommand. */
        class GetConversationSeqsCommand implements IGetConversationSeqsCommand {

            /**
             * Constructs a new GetConversationSeqsCommand.
             * @param [properties] Properties to set
             */
            constructor(properties?: ws.v1.IGetConversationSeqsCommand);

            /** GetConversationSeqsCommand conversationIds. */
            public conversationIds: string[];

            /**
             * Creates a new GetConversationSeqsCommand instance using the specified properties.
             * @param [properties] Properties to set
             * @returns GetConversationSeqsCommand instance
             */
            public static create(properties?: ws.v1.IGetConversationSeqsCommand): ws.v1.GetConversationSeqsCommand;

            /**
             * Encodes the specified GetConversationSeqsCommand message. Does not implicitly {@link ws.v1.GetConversationSeqsCommand.verify|verify} messages.
             * @param message GetConversationSeqsCommand message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            public static encode(message: ws.v1.IGetConversationSeqsCommand, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes a GetConversationSeqsCommand message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns GetConversationSeqsCommand
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            public static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): ws.v1.GetConversationSeqsCommand;

            /**
             * Gets the default type url for GetConversationSeqsCommand
             * @param [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns The default type url
             */
            public static getTypeUrl(typeUrlPrefix?: string): string;
        }

        /** Properties of a MarkConversationReadCommand. */
        interface IMarkConversationReadCommand {

            /** MarkConversationReadCommand conversationId */
            conversationId?: (string|null);

            /** MarkConversationReadCommand hasReadSeq */
            hasReadSeq?: (number|null);
        }

        /** Represents a MarkConversationReadCommand. */
        class MarkConversationReadCommand implements IMarkConversationReadCommand {

            /**
             * Constructs a new MarkConversationReadCommand.
             * @param [properties] Properties to set
             */
            constructor(properties?: ws.v1.IMarkConversationReadCommand);

            /** MarkConversationReadCommand conversationId. */
            public conversationId: string;

            /** MarkConversationReadCommand hasReadSeq. */
            public hasReadSeq: number;

            /**
             * Creates a new MarkConversationReadCommand instance using the specified properties.
             * @param [properties] Properties to set
             * @returns MarkConversationReadCommand instance
             */
            public static create(properties?: ws.v1.IMarkConversationReadCommand): ws.v1.MarkConversationReadCommand;

            /**
             * Encodes the specified MarkConversationReadCommand message. Does not implicitly {@link ws.v1.MarkConversationReadCommand.verify|verify} messages.
             * @param message MarkConversationReadCommand message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            public static encode(message: ws.v1.IMarkConversationReadCommand, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes a MarkConversationReadCommand message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns MarkConversationReadCommand
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            public static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): ws.v1.MarkConversationReadCommand;

            /**
             * Gets the default type url for MarkConversationReadCommand
             * @param [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns The default type url
             */
            public static getTypeUrl(typeUrlPrefix?: string): string;
        }

        /** Properties of a RawCommand. */
        interface IRawCommand {

            /** RawCommand command */
            command?: (string|null);

            /** RawCommand payloadJson */
            payloadJson?: (string|null);
        }

        /** Represents a RawCommand. */
        class RawCommand implements IRawCommand {

            /**
             * Constructs a new RawCommand.
             * @param [properties] Properties to set
             */
            constructor(properties?: ws.v1.IRawCommand);

            /** RawCommand command. */
            public command: string;

            /** RawCommand payloadJson. */
            public payloadJson: string;

            /**
             * Creates a new RawCommand instance using the specified properties.
             * @param [properties] Properties to set
             * @returns RawCommand instance
             */
            public static create(properties?: ws.v1.IRawCommand): ws.v1.RawCommand;

            /**
             * Encodes the specified RawCommand message. Does not implicitly {@link ws.v1.RawCommand.verify|verify} messages.
             * @param message RawCommand message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            public static encode(message: ws.v1.IRawCommand, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes a RawCommand message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns RawCommand
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            public static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): ws.v1.RawCommand;

            /**
             * Gets the default type url for RawCommand
             * @param [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns The default type url
             */
            public static getTypeUrl(typeUrlPrefix?: string): string;
        }

        /** Properties of a ServerFrame. */
        interface IServerFrame {

            /** ServerFrame events */
            events?: (ws.v1.IServerEvent[]|null);
        }

        /** Represents a ServerFrame. */
        class ServerFrame implements IServerFrame {

            /**
             * Constructs a new ServerFrame.
             * @param [properties] Properties to set
             */
            constructor(properties?: ws.v1.IServerFrame);

            /** ServerFrame events. */
            public events: ws.v1.IServerEvent[];

            /**
             * Creates a new ServerFrame instance using the specified properties.
             * @param [properties] Properties to set
             * @returns ServerFrame instance
             */
            public static create(properties?: ws.v1.IServerFrame): ws.v1.ServerFrame;

            /**
             * Encodes the specified ServerFrame message. Does not implicitly {@link ws.v1.ServerFrame.verify|verify} messages.
             * @param message ServerFrame message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            public static encode(message: ws.v1.IServerFrame, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes a ServerFrame message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns ServerFrame
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            public static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): ws.v1.ServerFrame;

            /**
             * Gets the default type url for ServerFrame
             * @param [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns The default type url
             */
            public static getTypeUrl(typeUrlPrefix?: string): string;
        }

        /** Properties of a ServerEvent. */
        interface IServerEvent {

            /** ServerEvent messageReceived */
            messageReceived?: (ws.v1.IMessage|null);

            /** ServerEvent messageDelivered */
            messageDelivered?: (ws.v1.IMessage|null);

            /** ServerEvent heartbeatAck */
            heartbeatAck?: (ws.v1.IHeartbeatAck|null);

            /** ServerEvent commandAck */
            commandAck?: (ws.v1.ICommandAck|null);

            /** ServerEvent error */
            error?: (ws.v1.IErrorEvent|null);

            /** ServerEvent raw */
            raw?: (ws.v1.IRawEvent|null);
        }

        /** Represents a ServerEvent. */
        class ServerEvent implements IServerEvent {

            /**
             * Constructs a new ServerEvent.
             * @param [properties] Properties to set
             */
            constructor(properties?: ws.v1.IServerEvent);

            /** ServerEvent messageReceived. */
            public messageReceived?: (ws.v1.IMessage|null);

            /** ServerEvent messageDelivered. */
            public messageDelivered?: (ws.v1.IMessage|null);

            /** ServerEvent heartbeatAck. */
            public heartbeatAck?: (ws.v1.IHeartbeatAck|null);

            /** ServerEvent commandAck. */
            public commandAck?: (ws.v1.ICommandAck|null);

            /** ServerEvent error. */
            public error?: (ws.v1.IErrorEvent|null);

            /** ServerEvent raw. */
            public raw?: (ws.v1.IRawEvent|null);

            /** ServerEvent event. */
            public event?: ("messageReceived"|"messageDelivered"|"heartbeatAck"|"commandAck"|"error"|"raw");

            /**
             * Creates a new ServerEvent instance using the specified properties.
             * @param [properties] Properties to set
             * @returns ServerEvent instance
             */
            public static create(properties?: ws.v1.IServerEvent): ws.v1.ServerEvent;

            /**
             * Encodes the specified ServerEvent message. Does not implicitly {@link ws.v1.ServerEvent.verify|verify} messages.
             * @param message ServerEvent message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            public static encode(message: ws.v1.IServerEvent, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes a ServerEvent message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns ServerEvent
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            public static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): ws.v1.ServerEvent;

            /**
             * Gets the default type url for ServerEvent
             * @param [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns The default type url
             */
            public static getTypeUrl(typeUrlPrefix?: string): string;
        }

        /** Properties of a Message. */
        interface IMessage {

            /** Message serverMsgId */
            serverMsgId?: (string|null);

            /** Message clientMsgId */
            clientMsgId?: (string|null);

            /** Message conversationId */
            conversationId?: (string|null);

            /** Message seq */
            seq?: (number|null);

            /** Message senderId */
            senderId?: (string|null);

            /** Message receiverId */
            receiverId?: (string|null);

            /** Message groupId */
            groupId?: (string|null);

            /** Message chatType */
            chatType?: (string|null);

            /** Message contentType */
            contentType?: (string|null);

            /** Message content */
            content?: (string|null);

            /** Message contentMetadataJson */
            contentMetadataJson?: (string|null);

            /** Message messageOrigin */
            messageOrigin?: (string|null);

            /** Message agentAccountId */
            agentAccountId?: (string|null);

            /** Message triggerServerMsgId */
            triggerServerMsgId?: (string|null);

            /** Message agentRunId */
            agentRunId?: (string|null);

            /** Message allowRecursiveTrigger */
            allowRecursiveTrigger?: (boolean|null);

            /** Message sendTime */
            sendTime?: (number|null);

            /** Message createdAt */
            createdAt?: (number|null);

            /** Message traceId */
            traceId?: (string|null);

            /** Message requestId */
            requestId?: (string|null);

            /** Message traceparent */
            traceparent?: (string|null);

            /** Message tracestate */
            tracestate?: (string|null);
        }

        /** Represents a Message. */
        class Message implements IMessage {

            /**
             * Constructs a new Message.
             * @param [properties] Properties to set
             */
            constructor(properties?: ws.v1.IMessage);

            /** Message serverMsgId. */
            public serverMsgId: string;

            /** Message clientMsgId. */
            public clientMsgId: string;

            /** Message conversationId. */
            public conversationId: string;

            /** Message seq. */
            public seq: number;

            /** Message senderId. */
            public senderId: string;

            /** Message receiverId. */
            public receiverId: string;

            /** Message groupId. */
            public groupId: string;

            /** Message chatType. */
            public chatType: string;

            /** Message contentType. */
            public contentType: string;

            /** Message content. */
            public content: string;

            /** Message contentMetadataJson. */
            public contentMetadataJson: string;

            /** Message messageOrigin. */
            public messageOrigin: string;

            /** Message agentAccountId. */
            public agentAccountId: string;

            /** Message triggerServerMsgId. */
            public triggerServerMsgId: string;

            /** Message agentRunId. */
            public agentRunId: string;

            /** Message allowRecursiveTrigger. */
            public allowRecursiveTrigger: boolean;

            /** Message sendTime. */
            public sendTime: number;

            /** Message createdAt. */
            public createdAt: number;

            /** Message traceId. */
            public traceId: string;

            /** Message requestId. */
            public requestId: string;

            /** Message traceparent. */
            public traceparent: string;

            /** Message tracestate. */
            public tracestate: string;

            /**
             * Creates a new Message instance using the specified properties.
             * @param [properties] Properties to set
             * @returns Message instance
             */
            public static create(properties?: ws.v1.IMessage): ws.v1.Message;

            /**
             * Encodes the specified Message message. Does not implicitly {@link ws.v1.Message.verify|verify} messages.
             * @param message Message message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            public static encode(message: ws.v1.IMessage, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes a Message message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns Message
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            public static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): ws.v1.Message;

            /**
             * Gets the default type url for Message
             * @param [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns The default type url
             */
            public static getTypeUrl(typeUrlPrefix?: string): string;
        }

        /** Properties of a HeartbeatAck. */
        interface IHeartbeatAck {

            /** HeartbeatAck requestId */
            requestId?: (string|null);

            /** HeartbeatAck traceId */
            traceId?: (string|null);

            /** HeartbeatAck connectionId */
            connectionId?: (string|null);

            /** HeartbeatAck userId */
            userId?: (string|null);

            /** HeartbeatAck instanceId */
            instanceId?: (string|null);

            /** HeartbeatAck serverTime */
            serverTime?: (number|null);
        }

        /** Represents a HeartbeatAck. */
        class HeartbeatAck implements IHeartbeatAck {

            /**
             * Constructs a new HeartbeatAck.
             * @param [properties] Properties to set
             */
            constructor(properties?: ws.v1.IHeartbeatAck);

            /** HeartbeatAck requestId. */
            public requestId: string;

            /** HeartbeatAck traceId. */
            public traceId: string;

            /** HeartbeatAck connectionId. */
            public connectionId: string;

            /** HeartbeatAck userId. */
            public userId: string;

            /** HeartbeatAck instanceId. */
            public instanceId: string;

            /** HeartbeatAck serverTime. */
            public serverTime: number;

            /**
             * Creates a new HeartbeatAck instance using the specified properties.
             * @param [properties] Properties to set
             * @returns HeartbeatAck instance
             */
            public static create(properties?: ws.v1.IHeartbeatAck): ws.v1.HeartbeatAck;

            /**
             * Encodes the specified HeartbeatAck message. Does not implicitly {@link ws.v1.HeartbeatAck.verify|verify} messages.
             * @param message HeartbeatAck message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            public static encode(message: ws.v1.IHeartbeatAck, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes a HeartbeatAck message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns HeartbeatAck
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            public static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): ws.v1.HeartbeatAck;

            /**
             * Gets the default type url for HeartbeatAck
             * @param [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns The default type url
             */
            public static getTypeUrl(typeUrlPrefix?: string): string;
        }

        /** Properties of a CommandAck. */
        interface ICommandAck {

            /** CommandAck requestId */
            requestId?: (string|null);

            /** CommandAck traceId */
            traceId?: (string|null);

            /** CommandAck command */
            command?: (string|null);

            /** CommandAck status */
            status?: (string|null);

            /** CommandAck error */
            error?: (ws.v1.ICommandError|null);

            /** CommandAck sendMessage */
            sendMessage?: (ws.v1.ISendMessageAck|null);

            /** CommandAck pullMessages */
            pullMessages?: (ws.v1.IPullMessagesAck|null);

            /** CommandAck getConversationSeqs */
            getConversationSeqs?: (ws.v1.IGetConversationSeqsAck|null);

            /** CommandAck markConversationRead */
            markConversationRead?: (ws.v1.IMarkConversationReadAck|null);

            /** CommandAck dataJson */
            dataJson?: (string|null);
        }

        /** Represents a CommandAck. */
        class CommandAck implements ICommandAck {

            /**
             * Constructs a new CommandAck.
             * @param [properties] Properties to set
             */
            constructor(properties?: ws.v1.ICommandAck);

            /** CommandAck requestId. */
            public requestId: string;

            /** CommandAck traceId. */
            public traceId: string;

            /** CommandAck command. */
            public command: string;

            /** CommandAck status. */
            public status: string;

            /** CommandAck error. */
            public error?: (ws.v1.ICommandError|null);

            /** CommandAck sendMessage. */
            public sendMessage?: (ws.v1.ISendMessageAck|null);

            /** CommandAck pullMessages. */
            public pullMessages?: (ws.v1.IPullMessagesAck|null);

            /** CommandAck getConversationSeqs. */
            public getConversationSeqs?: (ws.v1.IGetConversationSeqsAck|null);

            /** CommandAck markConversationRead. */
            public markConversationRead?: (ws.v1.IMarkConversationReadAck|null);

            /** CommandAck dataJson. */
            public dataJson: string;

            /** CommandAck result. */
            public result?: ("sendMessage"|"pullMessages"|"getConversationSeqs"|"markConversationRead");

            /**
             * Creates a new CommandAck instance using the specified properties.
             * @param [properties] Properties to set
             * @returns CommandAck instance
             */
            public static create(properties?: ws.v1.ICommandAck): ws.v1.CommandAck;

            /**
             * Encodes the specified CommandAck message. Does not implicitly {@link ws.v1.CommandAck.verify|verify} messages.
             * @param message CommandAck message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            public static encode(message: ws.v1.ICommandAck, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes a CommandAck message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns CommandAck
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            public static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): ws.v1.CommandAck;

            /**
             * Gets the default type url for CommandAck
             * @param [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns The default type url
             */
            public static getTypeUrl(typeUrlPrefix?: string): string;
        }

        /** Properties of a CommandError. */
        interface ICommandError {

            /** CommandError code */
            code?: (string|null);

            /** CommandError message */
            message?: (string|null);
        }

        /** Represents a CommandError. */
        class CommandError implements ICommandError {

            /**
             * Constructs a new CommandError.
             * @param [properties] Properties to set
             */
            constructor(properties?: ws.v1.ICommandError);

            /** CommandError code. */
            public code: string;

            /** CommandError message. */
            public message: string;

            /**
             * Creates a new CommandError instance using the specified properties.
             * @param [properties] Properties to set
             * @returns CommandError instance
             */
            public static create(properties?: ws.v1.ICommandError): ws.v1.CommandError;

            /**
             * Encodes the specified CommandError message. Does not implicitly {@link ws.v1.CommandError.verify|verify} messages.
             * @param message CommandError message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            public static encode(message: ws.v1.ICommandError, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes a CommandError message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns CommandError
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            public static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): ws.v1.CommandError;

            /**
             * Gets the default type url for CommandError
             * @param [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns The default type url
             */
            public static getTypeUrl(typeUrlPrefix?: string): string;
        }

        /** Properties of a SendMessageAck. */
        interface ISendMessageAck {

            /** SendMessageAck message */
            message?: (ws.v1.IMessage|null);

            /** SendMessageAck deduplicated */
            deduplicated?: (boolean|null);
        }

        /** Represents a SendMessageAck. */
        class SendMessageAck implements ISendMessageAck {

            /**
             * Constructs a new SendMessageAck.
             * @param [properties] Properties to set
             */
            constructor(properties?: ws.v1.ISendMessageAck);

            /** SendMessageAck message. */
            public message?: (ws.v1.IMessage|null);

            /** SendMessageAck deduplicated. */
            public deduplicated: boolean;

            /**
             * Creates a new SendMessageAck instance using the specified properties.
             * @param [properties] Properties to set
             * @returns SendMessageAck instance
             */
            public static create(properties?: ws.v1.ISendMessageAck): ws.v1.SendMessageAck;

            /**
             * Encodes the specified SendMessageAck message. Does not implicitly {@link ws.v1.SendMessageAck.verify|verify} messages.
             * @param message SendMessageAck message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            public static encode(message: ws.v1.ISendMessageAck, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes a SendMessageAck message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns SendMessageAck
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            public static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): ws.v1.SendMessageAck;

            /**
             * Gets the default type url for SendMessageAck
             * @param [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns The default type url
             */
            public static getTypeUrl(typeUrlPrefix?: string): string;
        }

        /** Properties of a PullMessagesAck. */
        interface IPullMessagesAck {

            /** PullMessagesAck messages */
            messages?: (ws.v1.IMessage[]|null);

            /** PullMessagesAck isEnd */
            isEnd?: (boolean|null);

            /** PullMessagesAck nextSeq */
            nextSeq?: (number|null);
        }

        /** Represents a PullMessagesAck. */
        class PullMessagesAck implements IPullMessagesAck {

            /**
             * Constructs a new PullMessagesAck.
             * @param [properties] Properties to set
             */
            constructor(properties?: ws.v1.IPullMessagesAck);

            /** PullMessagesAck messages. */
            public messages: ws.v1.IMessage[];

            /** PullMessagesAck isEnd. */
            public isEnd: boolean;

            /** PullMessagesAck nextSeq. */
            public nextSeq: number;

            /**
             * Creates a new PullMessagesAck instance using the specified properties.
             * @param [properties] Properties to set
             * @returns PullMessagesAck instance
             */
            public static create(properties?: ws.v1.IPullMessagesAck): ws.v1.PullMessagesAck;

            /**
             * Encodes the specified PullMessagesAck message. Does not implicitly {@link ws.v1.PullMessagesAck.verify|verify} messages.
             * @param message PullMessagesAck message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            public static encode(message: ws.v1.IPullMessagesAck, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes a PullMessagesAck message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns PullMessagesAck
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            public static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): ws.v1.PullMessagesAck;

            /**
             * Gets the default type url for PullMessagesAck
             * @param [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns The default type url
             */
            public static getTypeUrl(typeUrlPrefix?: string): string;
        }

        /** Properties of a ConversationSeqState. */
        interface IConversationSeqState {

            /** ConversationSeqState conversationId */
            conversationId?: (string|null);

            /** ConversationSeqState maxSeq */
            maxSeq?: (number|null);

            /** ConversationSeqState hasReadSeq */
            hasReadSeq?: (number|null);

            /** ConversationSeqState unreadCount */
            unreadCount?: (number|null);

            /** ConversationSeqState maxSeqTime */
            maxSeqTime?: (number|null);

            /** ConversationSeqState lastMessage */
            lastMessage?: (ws.v1.IMessage|null);
        }

        /** Represents a ConversationSeqState. */
        class ConversationSeqState implements IConversationSeqState {

            /**
             * Constructs a new ConversationSeqState.
             * @param [properties] Properties to set
             */
            constructor(properties?: ws.v1.IConversationSeqState);

            /** ConversationSeqState conversationId. */
            public conversationId: string;

            /** ConversationSeqState maxSeq. */
            public maxSeq: number;

            /** ConversationSeqState hasReadSeq. */
            public hasReadSeq: number;

            /** ConversationSeqState unreadCount. */
            public unreadCount: number;

            /** ConversationSeqState maxSeqTime. */
            public maxSeqTime: number;

            /** ConversationSeqState lastMessage. */
            public lastMessage?: (ws.v1.IMessage|null);

            /**
             * Creates a new ConversationSeqState instance using the specified properties.
             * @param [properties] Properties to set
             * @returns ConversationSeqState instance
             */
            public static create(properties?: ws.v1.IConversationSeqState): ws.v1.ConversationSeqState;

            /**
             * Encodes the specified ConversationSeqState message. Does not implicitly {@link ws.v1.ConversationSeqState.verify|verify} messages.
             * @param message ConversationSeqState message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            public static encode(message: ws.v1.IConversationSeqState, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes a ConversationSeqState message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns ConversationSeqState
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            public static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): ws.v1.ConversationSeqState;

            /**
             * Gets the default type url for ConversationSeqState
             * @param [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns The default type url
             */
            public static getTypeUrl(typeUrlPrefix?: string): string;
        }

        /** Properties of a GetConversationSeqsAck. */
        interface IGetConversationSeqsAck {

            /** GetConversationSeqsAck states */
            states?: (ws.v1.IConversationSeqState[]|null);
        }

        /** Represents a GetConversationSeqsAck. */
        class GetConversationSeqsAck implements IGetConversationSeqsAck {

            /**
             * Constructs a new GetConversationSeqsAck.
             * @param [properties] Properties to set
             */
            constructor(properties?: ws.v1.IGetConversationSeqsAck);

            /** GetConversationSeqsAck states. */
            public states: ws.v1.IConversationSeqState[];

            /**
             * Creates a new GetConversationSeqsAck instance using the specified properties.
             * @param [properties] Properties to set
             * @returns GetConversationSeqsAck instance
             */
            public static create(properties?: ws.v1.IGetConversationSeqsAck): ws.v1.GetConversationSeqsAck;

            /**
             * Encodes the specified GetConversationSeqsAck message. Does not implicitly {@link ws.v1.GetConversationSeqsAck.verify|verify} messages.
             * @param message GetConversationSeqsAck message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            public static encode(message: ws.v1.IGetConversationSeqsAck, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes a GetConversationSeqsAck message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns GetConversationSeqsAck
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            public static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): ws.v1.GetConversationSeqsAck;

            /**
             * Gets the default type url for GetConversationSeqsAck
             * @param [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns The default type url
             */
            public static getTypeUrl(typeUrlPrefix?: string): string;
        }

        /** Properties of a MarkConversationReadAck. */
        interface IMarkConversationReadAck {

            /** MarkConversationReadAck conversationId */
            conversationId?: (string|null);

            /** MarkConversationReadAck hasReadSeq */
            hasReadSeq?: (number|null);

            /** MarkConversationReadAck maxSeq */
            maxSeq?: (number|null);

            /** MarkConversationReadAck unreadCount */
            unreadCount?: (number|null);

            /** MarkConversationReadAck updated */
            updated?: (boolean|null);
        }

        /** Represents a MarkConversationReadAck. */
        class MarkConversationReadAck implements IMarkConversationReadAck {

            /**
             * Constructs a new MarkConversationReadAck.
             * @param [properties] Properties to set
             */
            constructor(properties?: ws.v1.IMarkConversationReadAck);

            /** MarkConversationReadAck conversationId. */
            public conversationId: string;

            /** MarkConversationReadAck hasReadSeq. */
            public hasReadSeq: number;

            /** MarkConversationReadAck maxSeq. */
            public maxSeq: number;

            /** MarkConversationReadAck unreadCount. */
            public unreadCount: number;

            /** MarkConversationReadAck updated. */
            public updated: boolean;

            /**
             * Creates a new MarkConversationReadAck instance using the specified properties.
             * @param [properties] Properties to set
             * @returns MarkConversationReadAck instance
             */
            public static create(properties?: ws.v1.IMarkConversationReadAck): ws.v1.MarkConversationReadAck;

            /**
             * Encodes the specified MarkConversationReadAck message. Does not implicitly {@link ws.v1.MarkConversationReadAck.verify|verify} messages.
             * @param message MarkConversationReadAck message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            public static encode(message: ws.v1.IMarkConversationReadAck, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes a MarkConversationReadAck message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns MarkConversationReadAck
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            public static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): ws.v1.MarkConversationReadAck;

            /**
             * Gets the default type url for MarkConversationReadAck
             * @param [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns The default type url
             */
            public static getTypeUrl(typeUrlPrefix?: string): string;
        }

        /** Properties of an ErrorEvent. */
        interface IErrorEvent {

            /** ErrorEvent requestId */
            requestId?: (string|null);

            /** ErrorEvent traceId */
            traceId?: (string|null);

            /** ErrorEvent code */
            code?: (string|null);

            /** ErrorEvent message */
            message?: (string|null);
        }

        /** Represents an ErrorEvent. */
        class ErrorEvent implements IErrorEvent {

            /**
             * Constructs a new ErrorEvent.
             * @param [properties] Properties to set
             */
            constructor(properties?: ws.v1.IErrorEvent);

            /** ErrorEvent requestId. */
            public requestId: string;

            /** ErrorEvent traceId. */
            public traceId: string;

            /** ErrorEvent code. */
            public code: string;

            /** ErrorEvent message. */
            public message: string;

            /**
             * Creates a new ErrorEvent instance using the specified properties.
             * @param [properties] Properties to set
             * @returns ErrorEvent instance
             */
            public static create(properties?: ws.v1.IErrorEvent): ws.v1.ErrorEvent;

            /**
             * Encodes the specified ErrorEvent message. Does not implicitly {@link ws.v1.ErrorEvent.verify|verify} messages.
             * @param message ErrorEvent message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            public static encode(message: ws.v1.IErrorEvent, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes an ErrorEvent message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns ErrorEvent
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            public static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): ws.v1.ErrorEvent;

            /**
             * Gets the default type url for ErrorEvent
             * @param [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns The default type url
             */
            public static getTypeUrl(typeUrlPrefix?: string): string;
        }

        /** Properties of a RawEvent. */
        interface IRawEvent {

            /** RawEvent type */
            type?: (string|null);

            /** RawEvent dataJson */
            dataJson?: (string|null);
        }

        /** Represents a RawEvent. */
        class RawEvent implements IRawEvent {

            /**
             * Constructs a new RawEvent.
             * @param [properties] Properties to set
             */
            constructor(properties?: ws.v1.IRawEvent);

            /** RawEvent type. */
            public type: string;

            /** RawEvent dataJson. */
            public dataJson: string;

            /**
             * Creates a new RawEvent instance using the specified properties.
             * @param [properties] Properties to set
             * @returns RawEvent instance
             */
            public static create(properties?: ws.v1.IRawEvent): ws.v1.RawEvent;

            /**
             * Encodes the specified RawEvent message. Does not implicitly {@link ws.v1.RawEvent.verify|verify} messages.
             * @param message RawEvent message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            public static encode(message: ws.v1.IRawEvent, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes a RawEvent message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns RawEvent
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            public static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): ws.v1.RawEvent;

            /**
             * Gets the default type url for RawEvent
             * @param [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns The default type url
             */
            public static getTypeUrl(typeUrlPrefix?: string): string;
        }
    }
}
